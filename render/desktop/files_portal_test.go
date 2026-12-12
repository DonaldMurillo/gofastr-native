package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

type fakePortalProbe struct {
	owned           bool
	ownedErr        error
	activatable     []string
	activatableErr  error
	version         uint32
	versionErr      error
	closed          bool
	ownedCalls      int
	activatableCall int
	versionCalls    int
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

func (f *fakePortalProbe) Close() error {
	f.closed = true
	return nil
}

type fakePortalRequest struct {
	mu           sync.Mutex
	uniqueName   string
	subscribeErr error
	openErr      error
	saveErr      error
	returnPath   string

	events         []string
	expectedPath   string
	openTitle      string
	openParent     string
	openOpts       portalOpenOptions
	saveTitle      string
	saveParent     string
	saveOpts       portalSaveOptions
	closedRequests []string
	unsubscribed   bool
	closed         bool

	responses chan portalResponse
	onOpen    func(req *fakePortalRequest, expectedPath string)
	onSave    func(req *fakePortalRequest, expectedPath string)
	onClose   func(requestPath string)
}

func newFakePortalRequest(uniqueName string) *fakePortalRequest {
	return &fakePortalRequest{
		uniqueName: uniqueName,
		responses:  make(chan portalResponse, 8),
	}
}

func (f *fakePortalRequest) UniqueName() string { return f.uniqueName }

func (f *fakePortalRequest) SubscribeResponses(_ context.Context, expectedPath string) (<-chan portalResponse, func(), error) {
	f.mu.Lock()
	f.events = append(f.events, "subscribe")
	f.expectedPath = expectedPath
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

func (f *fakePortalRequest) OpenFile(_ context.Context, parentWindow, title string, options portalOpenOptions) (string, error) {
	f.mu.Lock()
	f.events = append(f.events, "open")
	f.openParent = parentWindow
	f.openTitle = title
	f.openOpts = options
	expected := f.expectedPath
	ret := f.returnPath
	if ret == "" {
		ret = expected
	}
	err := f.openErr
	hook := f.onOpen
	f.mu.Unlock()
	if hook != nil {
		hook(f, expected)
	}
	if err != nil {
		return "", err
	}
	return ret, nil
}

func (f *fakePortalRequest) SaveFile(_ context.Context, parentWindow, title string, options portalSaveOptions) (string, error) {
	f.mu.Lock()
	f.events = append(f.events, "save")
	f.saveParent = parentWindow
	f.saveTitle = title
	f.saveOpts = options
	expected := f.expectedPath
	ret := f.returnPath
	if ret == "" {
		ret = expected
	}
	err := f.saveErr
	hook := f.onSave
	f.mu.Unlock()
	if hook != nil {
		hook(f, expected)
	}
	if err != nil {
		return "", err
	}
	return ret, nil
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

func TestPortalAvailable(t *testing.T) {
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	for _, tc := range []struct {
		name      string
		ctx       context.Context
		probe     *fakePortalProbe
		connectEr error
		want      uint32
		wantVer   int
		wantAct   int
	}{
		{
			name:    "owned with FileChooser version 3",
			ctx:     context.Background(),
			probe:   &fakePortalProbe{owned: true, version: 3},
			want:    3,
			wantVer: 1,
		},
		{
			name:    "owned but missing FileChooser interface",
			ctx:     context.Background(),
			probe:   &fakePortalProbe{owned: true, versionErr: errors.New("unknown interface")},
			wantVer: 1,
		},
		{
			name:    "owned with version zero",
			ctx:     context.Background(),
			probe:   &fakePortalProbe{owned: true, version: 0},
			wantVer: 1,
		},
		{
			name:    "activatable with FileChooser version 1",
			ctx:     context.Background(),
			probe:   &fakePortalProbe{activatable: []string{"org.example.Other", portalBusName}, version: 1},
			want:    1,
			wantVer: 1,
			wantAct: 1,
		},
		{
			name:    "activatable frontend without FileChooser",
			ctx:     context.Background(),
			probe:   &fakePortalProbe{activatable: []string{portalBusName}, versionErr: errors.New("unknown interface")},
			wantVer: 1,
			wantAct: 1,
		},
		{
			name:    "not owned and not activatable",
			ctx:     context.Background(),
			probe:   &fakePortalProbe{owned: false, activatable: []string{"org.example.Other"}},
			wantAct: 1,
		},
		{
			name:      "session bus unavailable",
			ctx:       context.Background(),
			connectEr: errors.New("no DBUS_SESSION_BUS_ADDRESS"),
		},
		{
			name:  "NameHasOwner error",
			ctx:   context.Background(),
			probe: &fakePortalProbe{ownedErr: errors.New("bus closed")},
		},
		{
			name:    "ListActivatableNames error",
			ctx:     context.Background(),
			probe:   &fakePortalProbe{activatableErr: errors.New("bus closed")},
			wantAct: 1,
		},
		{
			name:  "canceled context skips bus",
			ctx:   canceledCtx,
			probe: &fakePortalProbe{owned: true, version: 3},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := portalFileChooserVersion(tc.ctx, func(context.Context) (portalProbeClient, error) {
				if tc.connectEr != nil {
					return nil, tc.connectEr
				}
				return tc.probe, nil
			})
			if got != tc.want {
				t.Fatalf("portalFileChooserVersion = %d, want %d", got, tc.want)
			}
			if tc.probe != nil && tc.ctx.Err() == nil && tc.connectEr == nil {
				if !tc.probe.closed {
					t.Fatal("probe connection was not closed")
				}
				if tc.probe.versionCalls != tc.wantVer || tc.probe.activatableCall != tc.wantAct {
					t.Fatalf("versionCalls=%d (want %d), activatableCalls=%d (want %d)",
						tc.probe.versionCalls, tc.wantVer, tc.probe.activatableCall, tc.wantAct)
				}
			}
		})
	}

	empty := buildPortalFileDialogs(context.Background(), 0, func(context.Context) (portalRequestClient, error) {
		t.Fatal("unavailable portal should not connect")
		return nil, nil
	})
	if empty.choose != nil || empty.chooseStream != nil || empty.chooseMultiple != nil {
		t.Fatalf("unavailable portal produced non-empty dialogs: %+v", empty)
	}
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
			if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
				t.Fatal(err)
			}
			if cmd.Kind == "hello" {
				hello = cmd.Hello
			}
			return f.Command(payload)
		}}
		w := newScreensWithFileDialogs(app, t.TempDir(), func(work func() func()) { work()() }, nil, dialogs, nil)
		w.view()
		if hello == nil {
			t.Fatal("missing hello")
		}
		ops := hello.Operations[nativeui.CapabilityFiles]
		if slices.Contains(ops, nativeui.FileFolderImportOperation) != (version >= 3) ||
			slices.Contains(ops, nativeui.FileMultiImportOperation) != (version >= 1) ||
			slices.Contains(ops, nativeui.FileStreamOperation) != (version >= 1) {
			t.Errorf("FileChooser v%d operations = %v", version, ops)
		}
		if err := w.controller.Shutdown(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPortalSenderAndRequestPath(t *testing.T) {
	got, ok := portalRequestPath(":1.42", "gofastr_abc123")
	if !ok || got != "/org/freedesktop/portal/desktop/request/1_42/gofastr_abc123" {
		t.Fatalf("portalRequestPath = %q, %t", got, ok)
	}
	for _, bad := range []struct{ sender, token string }{
		{"", "tok"},
		{"1.42", "tok"},
		{":", "tok"},
		{":1.42", ""},
		{":1.42", "bad/token"},
		{":1.42", "bad-token"},
		{":1.42/extra", "tok"},
	} {
		if p, ok := portalRequestPath(bad.sender, bad.token); ok {
			t.Fatalf("portalRequestPath(%q, %q) unexpectedly succeeded: %q", bad.sender, bad.token, p)
		}
	}
	token, err := newPortalHandleToken()
	if err != nil || !strings.HasPrefix(token, "gofastr_") || !isValidPortalToken(token) {
		t.Fatalf("newPortalHandleToken = %q, %v", token, err)
	}
}

func TestSanitizePortalFileNameAndFilters(t *testing.T) {
	for input, want := range map[string]string{
		"report.txt":          "report.txt",
		"../etc/passwd":       "passwd",
		`C:\dir\sub\notes.md`: "notes.md",
		"bad\x00name\n\t.txt": "badname.txt",
		".":                   "",
		"..":                  "",
		"dir/":                "",
		"   ":                 "",
		"/":                   "",
		"  hello world.pdf  ": "hello world.pdf",
	} {
		if got := sanitizePortalFileName(input); got != want {
			t.Errorf("sanitizePortalFileName(%q) = %q, want %q", input, got, want)
		}
	}

	filters := portalFiltersForExtensions([]string{".txt", ".md", ".TXT", "../bad"})
	if len(filters) != 1 || filters[0].Name != "*.txt, *.md" {
		t.Fatalf("unexpected extension filters: %+v", filters)
	}
	wantRules := []portalFilterRule{
		{Type: portalFilterGlob, Pattern: "*.txt"},
		{Type: portalFilterGlob, Pattern: "*.TXT"},
		{Type: portalFilterGlob, Pattern: "*.md"},
		{Type: portalFilterGlob, Pattern: "*.MD"},
	}
	if !slices.Equal(filters[0].Rules, wantRules) {
		t.Fatalf("extension filter rules = %+v, want %+v", filters[0].Rules, wantRules)
	}
	if got := portalFiltersForExtensions(nil); got != nil {
		t.Fatalf("empty extensions produced filters: %+v", got)
	}

	saveFilters := portalFiltersForSave("note.md", "text/markdown; charset=utf-8")
	if len(saveFilters) != 1 || saveFilters[0].Name != "*.md" {
		t.Fatalf("unexpected save filters: %+v", saveFilters)
	}
	wantSaveRules := []portalFilterRule{
		{Type: portalFilterGlob, Pattern: "*.md"},
		{Type: portalFilterGlob, Pattern: "*.MD"},
		{Type: portalFilterMIME, Pattern: "text/markdown"},
	}
	if !slices.Equal(saveFilters[0].Rules, wantSaveRules) {
		t.Fatalf("save filter rules = %+v, want %+v", saveFilters[0].Rules, wantSaveRules)
	}
	if got := portalFiltersForSave("README", "application/octet-stream"); got != nil {
		t.Fatalf("generic save produced unexpected filter: %+v", got)
	}
	mimeOnly := portalFiltersForSave("README", "application/pdf")
	if len(mimeOnly) != 1 || mimeOnly[0].Name != "application/pdf" ||
		!slices.Equal(mimeOnly[0].Rules, []portalFilterRule{{Type: portalFilterMIME, Pattern: "application/pdf"}}) {
		t.Fatalf("MIME-only save filter = %+v", mimeOnly)
	}
}

func TestDecodePortalFileURI(t *testing.T) {
	valid := map[string]string{
		"file:///home/user/doc.txt":            "/home/user/doc.txt",
		"file:///tmp/hello%20world/%C3%A9.txt": "/tmp/hello world/é.txt",
		"file://localhost/tmp/note.md":         "/tmp/note.md",
		"file://LOCALHOST/tmp/note.md":         "/tmp/note.md",
		"file:///tmp/what%3F%23.txt":           "/tmp/what?#.txt",
		"file:///tmp/literal%2520percent.txt":  "/tmp/literal%20percent.txt",
	}
	for raw, want := range valid {
		got, err := decodePortalFileURI(raw)
		if err != nil || got != want {
			t.Errorf("decodePortalFileURI(%q) = (%q, %v), want (%q, nil)", raw, got, err, want)
		}
	}

	invalid := []string{
		"",
		"http://example.com/file.txt",
		"https://example.com/file.txt",
		"content://provider/doc/1",
		"file:/tmp/a.txt",
		"file:relative.txt",
		"/tmp/plain-path.txt",
		"file://server/share/file.txt",
		"file://localho\u017ft/tmp/file.txt",
		"file://localho%C5%BFt/tmp/file.txt",
		"file:///tmp/../etc",
		"file:///tmp/%2e%2e/etc",
		"file:///tmp/./etc",
		"file:////host.example.com/share/report.txt",
		"file://localhost//host.example.com/share/report.txt",
		"file://127.0.0.1/tmp/file.txt",
		"file://user@localhost/tmp/file.txt",
		"file://localhost:8080/tmp/file.txt",
		"file:///tmp/file.txt?query=1",
		"file:///tmp/file.txt?",
		"file:///tmp/file.txt#fragment",
		"file:///tmp/file.txt#",
		"file:///tmp/raw space.txt",
		"file:///tmp/raw[brackets].txt",
		`file:///tmp/raw\backslash.txt`,
		"file:///tmp/raw\u00e9.txt",
		"file:///tmp/bad%00name.txt",
		"file:///tmp/bad\x00name.txt",
		"file:///tmp/bad%2Fname.txt",
		"file:///tmp/bad%2fname.txt",
		"file:///tmp/bad%ZZ.txt",
		"file:///tmp/bad%2",
		"file://",
		"file://localhost",
		"file:///",
		"file:///tmp/",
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
	t.Run("OpenFile single pick subscribes before call and handles fast response", func(t *testing.T) {
		fake := newFakePortalRequest(":1.77")
		fake.onOpen = func(req *fakePortalRequest, expected string) {
			// Deliver the Response BEFORE OpenFile even returns to verify zero race.
			req.responses <- portalResponse{
				Path:    expected,
				Code:    portalResponseSuccess,
				URIs:    []string{"file:///tmp/hello%20world.txt"},
				HasURIs: true,
			}
		}
		chooser := newPortalFileChooser(context.Background(), func(context.Context) (portalRequestClient, error) {
			return fake, nil
		})
		chooser.newToken = func() (string, error) { return "tok_single", nil }

		gotPath, status := chooser.choose(nativeui.FileRequest{
			Pick: &files.Pick{Title: "Import note", Extensions: []string{".txt"}, MaxBytes: 1024},
		})
		if status != nativeui.EffectCompleted || gotPath != "/tmp/hello world.txt" {
			t.Fatalf("choose = (%q, %q)", gotPath, status)
		}
		if fake.openParent != "" || fake.openTitle != "Import note" || !fake.openOpts.Modal || fake.openOpts.Multiple || fake.openOpts.HandleToken != "tok_single" {
			t.Fatalf("unexpected OpenFile args: parent=%q title=%q opts=%+v", fake.openParent, fake.openTitle, fake.openOpts)
		}
		if fake.expectedPath != "/org/freedesktop/portal/desktop/request/1_77/tok_single" {
			t.Fatalf("expectedPath = %q", fake.expectedPath)
		}
		if len(fake.events) < 4 || fake.events[0] != "subscribe" || fake.events[1] != "open" || !fake.unsubscribed || !fake.closed {
			t.Fatalf("unexpected lifecycle events=%v unsub=%t closed=%t", fake.events, fake.unsubscribed, fake.closed)
		}
	})

	t.Run("OpenFile handles mismatched portal request path and ignores unrelated signal", func(t *testing.T) {
		fake := newFakePortalRequest(":1.88")
		fake.returnPath = "/org/freedesktop/portal/desktop/request/1_88/alt_handle"
		fake.onOpen = func(req *fakePortalRequest, expected string) {
			req.responses <- portalResponse{Path: "/org/freedesktop/portal/desktop/request/1_88/other", Code: portalResponseCancelled}
			req.responses <- portalResponse{Path: req.returnPath, Code: portalResponseSuccess, URIs: []string{"file://localhost/tmp/picked.md"}, HasURIs: true}
		}
		chooser := newPortalFileChooser(context.Background(), func(context.Context) (portalRequestClient, error) { return fake, nil })
		chooser.newToken = func() (string, error) { return "tok_mismatch", nil }

		gotPath, status := chooser.choose(nativeui.FileRequest{
			Pick: &files.Pick{Title: "Open", MaxBytes: 16},
		})
		if status != nativeui.EffectCompleted || gotPath != "/tmp/picked.md" {
			t.Fatalf("choose = (%q, %q)", gotPath, status)
		}
	})

	t.Run("SaveFile sanitizes current_name and passes MIME filter", func(t *testing.T) {
		fake := newFakePortalRequest(":1.19")
		fake.onSave = func(req *fakePortalRequest, expected string) {
			req.responses <- portalResponse{Path: expected, Code: portalResponseSuccess, URIs: []string{"file:///tmp/out.txt"}, HasURIs: true}
		}
		chooser := newPortalFileChooser(context.Background(), func(context.Context) (portalRequestClient, error) { return fake, nil })
		chooser.newToken = func() (string, error) { return "tok_save", nil }

		gotPath, status := chooser.choose(nativeui.FileRequest{
			Export: &files.Document{Name: "../dir/out\x00.txt", MediaType: "text/plain; charset=utf-8", Data: []byte("hi")},
		})
		if status != nativeui.EffectCompleted || gotPath != "/tmp/out.txt" {
			t.Fatalf("save choose = (%q, %q)", gotPath, status)
		}
		if fake.saveTitle != "Save file" || !fake.saveOpts.Modal || fake.saveOpts.CurrentName != "out.txt" || len(fake.saveOpts.Filters) != 1 {
			t.Fatalf("unexpected SaveFile args: title=%q opts=%+v", fake.saveTitle, fake.saveOpts)
		}
	})

	t.Run("MultiPick sets multiple=true, preserves order, and enforces bounds", func(t *testing.T) {
		pick := &files.MultiPick{Title: "Import files", Extensions: []string{".txt"}, MaxFiles: 2, MaxBytes: 16, MaxTotalBytes: 32}
		id := t.Name()
		filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
		defer filebridge.Release(id)

		fake := newFakePortalRequest(":1.20")
		fake.onOpen = func(req *fakePortalRequest, expected string) {
			req.responses <- portalResponse{
				Path:    expected,
				Code:    portalResponseSuccess,
				URIs:    []string{"file:///tmp/b.txt", "file:///tmp/a.txt"},
				HasURIs: true,
			}
		}
		chooser := newPortalFileChooser(context.Background(), func(context.Context) (portalRequestClient, error) { return fake, nil })
		chooser.newToken = func() (string, error) { return "tok_multi", nil }

		paths, status := chooser.chooseMultiple(id, nativeui.FileRequest{MultiPick: pick})
		if status != nativeui.EffectCompleted || !slices.Equal(paths, []string{"/tmp/b.txt", "/tmp/a.txt"}) {
			t.Fatalf("chooseMultiple = (%v, %q)", paths, status)
		}
		if !fake.openOpts.Multiple || !fake.openOpts.Modal {
			t.Fatalf("MultiPick options = %+v", fake.openOpts)
		}

		// Over MaxFiles must fail whole selection.
		fakeOver := newFakePortalRequest(":1.21")
		fakeOver.onOpen = func(req *fakePortalRequest, expected string) {
			req.responses <- portalResponse{
				Path:    expected,
				Code:    portalResponseSuccess,
				URIs:    []string{"file:///tmp/1.txt", "file:///tmp/2.txt", "file:///tmp/3.txt"},
				HasURIs: true,
			}
		}
		chooserOver := newPortalFileChooser(context.Background(), func(context.Context) (portalRequestClient, error) { return fakeOver, nil })
		if got, st := chooserOver.chooseMultiple(id, nativeui.FileRequest{MultiPick: pick}); st != nativeui.EffectFailed || got != nil {
			t.Fatalf("over-limit MultiPick = (%v, %q), want failed", got, st)
		}

		// Any invalid URI in multi-pick must fail whole selection.
		fakeBadURI := newFakePortalRequest(":1.22")
		fakeBadURI.onOpen = func(req *fakePortalRequest, expected string) {
			req.responses <- portalResponse{
				Path:    expected,
				Code:    portalResponseSuccess,
				URIs:    []string{"file:///tmp/1.txt", "file://remote/share/2.txt"},
				HasURIs: true,
			}
		}
		chooserBad := newPortalFileChooser(context.Background(), func(context.Context) (portalRequestClient, error) { return fakeBadURI, nil })
		if got, st := chooserBad.chooseMultiple(id, nativeui.FileRequest{MultiPick: pick}); st != nativeui.EffectFailed || got != nil {
			t.Fatalf("invalid URI MultiPick = (%v, %q), want failed", got, st)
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
					fake.onOpen = func(req *fakePortalRequest, expected string) {
						resp.Path = expected
						req.responses <- resp
					}
				}
				chooser := newPortalFileChooser(context.Background(), func(context.Context) (portalRequestClient, error) { return fake, nil })
				_, status := chooser.choose(nativeui.FileRequest{Pick: &files.Pick{Title: "Open", MaxBytes: 16}})
				if status != tc.want {
					t.Fatalf("status = %q, want %q", status, tc.want)
				}
				if !fake.unsubscribed || !fake.closed {
					t.Fatalf("cleanup missed: unsub=%t closed=%t", fake.unsubscribed, fake.closed)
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
			if result.Status != tc.want || filebridge.Check(id) == nil || transfer.BorrowMultiImport() != nil {
				t.Fatalf("result = %+v, want %s with no transfer", result, tc.want)
			}
			if tc.version < 3 {
				if len(fake.events) != 0 {
					t.Fatalf("old portal events = %v", fake.events)
				}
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
	t.Run("window context cancel closes active request", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		opened := make(chan struct{})
		fake := newFakePortalRequest(":1.50")
		fake.onOpen = func(*fakePortalRequest, string) { close(opened) }
		chooser := newPortalFileChooser(ctx, func(context.Context) (portalRequestClient, error) { return fake, nil })
		chooser.newToken = func() (string, error) { return "tok_cancel", nil }

		done := make(chan nativeui.EffectStatus, 1)
		go func() {
			_, status := chooser.choose(nativeui.FileRequest{Pick: &files.Pick{Title: "Open", MaxBytes: 16}})
			done <- status
		}()

		select {
		case <-opened:
		case <-time.After(5 * time.Second):
			t.Fatal("OpenFile was not called")
		}
		cancel()

		select {
		case status := <-done:
			if status != nativeui.EffectCancelled {
				t.Fatalf("status = %q, want cancelled", status)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("canceled portal dialog hung")
		}
		fake.mu.Lock()
		closedReqs := slices.Clone(fake.closedRequests)
		unsub, closed := fake.unsubscribed, fake.closed
		fake.mu.Unlock()
		wantPath := "/org/freedesktop/portal/desktop/request/1_50/tok_cancel"
		if !slices.Equal(closedReqs, []string{wantPath}) || !unsub || !closed {
			t.Fatalf("closedRequests=%v unsub=%t closed=%t", closedReqs, unsub, closed)
		}
	})

	t.Run("filebridge ticket cancel closes active portal request", func(t *testing.T) {
		pick := &files.MultiPick{Title: "Open files", MaxFiles: 2, MaxBytes: 16, MaxTotalBytes: 32}
		id := t.Name()
		filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
		defer filebridge.Release(id)

		opened := make(chan struct{})
		fake := newFakePortalRequest(":1.51")
		fake.onOpen = func(*fakePortalRequest, string) { close(opened) }
		chooser := newPortalFileChooser(context.Background(), func(context.Context) (portalRequestClient, error) { return fake, nil })
		chooser.newToken = func() (string, error) { return "tok_ticket", nil }

		done := make(chan nativeui.EffectStatus, 1)
		go func() {
			_, status := chooser.chooseMultiple(id, nativeui.FileRequest{MultiPick: pick})
			done <- status
		}()

		select {
		case <-opened:
		case <-time.After(5 * time.Second):
			t.Fatal("OpenFile was not called")
		}
		filebridge.Cancel(id)

		select {
		case status := <-done:
			if status != nativeui.EffectCancelled {
				t.Fatalf("status = %q, want cancelled", status)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("ticket-canceled portal dialog hung")
		}
		fake.mu.Lock()
		closedReqs := slices.Clone(fake.closedRequests)
		fake.mu.Unlock()
		wantPath := "/org/freedesktop/portal/desktop/request/1_51/tok_ticket"
		if !slices.Equal(closedReqs, []string{wantPath}) {
			t.Fatalf("closedRequests=%v, want [%s]", closedReqs, wantPath)
		}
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
		if filebridge.Check(first) != nil {
			t.Fatal("first ticket should remain live until replaced or closed")
		}
		folder := &files.FolderPick{Title: "Choose folder", MaxFiles: pick.MaxFiles, MaxBytes: pick.MaxBytes, MaxTotalBytes: pick.MaxTotalBytes}
		chooser.chooseStream(second, nativeui.FileRequest{FolderPick: folder})
		if filebridge.Check(first) == nil || filebridge.Check(second) != nil {
			t.Fatal("folder pick should revoke first ticket and keep second live")
		}
		chooser.close()
		if filebridge.Check(second) == nil {
			t.Fatal("close should revoke tracked multi-import ticket")
		}
		if _, status := chooser.chooseMultiple(second, nativeui.FileRequest{MultiPick: pick}); status != nativeui.EffectCancelled {
			t.Fatalf("closed chooser returned %q, want cancelled", status)
		}
	})
}

func checkFolderSnapshots(t *testing.T, dir string, want int) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	count := len(entries)
	// Unix unlinks each snapshot immediately. Linux exposes the open files.
	if runtime.GOOS == "linux" {
		fds, err := os.ReadDir("/proc/self/fd")
		if err != nil {
			t.Fatal(err)
		}
		for _, fd := range fds {
			target, _ := os.Readlink(filepath.Join("/proc/self/fd", fd.Name()))
			if strings.HasPrefix(target, dir+"/") {
				count++
			}
		}
	} else if runtime.GOOS != "windows" {
		want = 0
	}
	if count != want {
		t.Fatalf("scratch files or open descriptors = %d, want %d", count, want)
	}
}

func TestPortalScreensEndToEndAndTeardown(t *testing.T) {
	inputDir := t.TempDir()
	dataDir := t.TempDir()
	docPath := filepath.Join(inputDir, "note.txt")
	savePath := filepath.Join(inputDir, "exported.txt")
	streamInPath := filepath.Join(inputDir, "stream.bin")
	streamOutPath := filepath.Join(inputDir, "stream-out.bin")
	multiOne := filepath.Join(inputDir, "one.txt")
	multiTwo := filepath.Join(inputDir, "two.txt")
	for p, content := range map[string]string{
		docPath:      "hello portal",
		streamInPath: "streamed payload",
		multiOne:     "first",
		multiTwo:     "second",
	} {
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Map virtual POSIX portal paths to real temp files so this test runs on
	// Windows, macOS, and Linux while exercising strict POSIX file:// decoding.
	virtualFiles := map[string]string{
		"/virtual/folder":         inputDir,
		"/virtual/note.txt":       docPath,
		"/virtual/exported.txt":   savePath,
		"/virtual/stream.bin":     streamInPath,
		"/virtual/stream-out.bin": streamOutPath,
		"/virtual/one.txt":        multiOne,
		"/virtual/two.txt":        multiTwo,
	}
	toURI := func(virtualPath string) string {
		parts := strings.Split(virtualPath, "/")
		for i, seg := range parts {
			parts[i] = url.PathEscape(seg)
		}
		return "file://" + strings.Join(parts, "/")
	}

	if err := os.Mkdir(filepath.Join(inputDir, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"a.css": "first", "sub/b.c\u017fs": "second"} {
		if err := os.WriteFile(filepath.Join(inputDir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	folderStarted := make(chan struct{})
	releaseFolder := make(chan struct{})
	unblockFolder := sync.OnceFunc(func() { close(releaseFolder) })
	defer unblockFolder()
	folderDone := make(chan error, 1)
	var (
		folderNames       []string
		folderCalls       int
		fileResultTimeout string
		timedOutTicket    string
		timedOutRequest   string
		completions       []string
		gotContract       nativeui.Contract
		importedDoc       *files.Document
		streamedBody      string
		multiNames        []string
		multiBodies       []string
		commandPayloads   []string
	)
	app, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			gotContract, _ = nativeui.RendererContract(ctx)
			return nativeui.Screen{
				Title: "Portal Files",
				Form: &nativeui.Form{Fields: []nativeui.Field{
					{Key: "body", Label: "Body", Kind: "multiline", Value: "baseline"},
				}},
				Actions: []nativeui.Action{
					{ID: "pick", Label: "Open", Icon: nativeui.IconFile},
					{ID: "export", Label: "Save"},
					{ID: "stream-in", Label: "Stream In"},
					{ID: "stream-out", Label: "Stream Out"},
					{ID: "multi", Label: "Multi Import"},
					{ID: "folder", Label: "Import folder"},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"pick": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{
					ID:   "pick",
					Pick: &files.Pick{Title: "Open note", Extensions: []string{".txt"}, MaxBytes: 1024},
				}}, nil
			},
			"export": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{
					ID:     "export",
					Export: &files.Document{Name: "exported.txt", MediaType: "text/plain", Data: []byte(req.Values["body"])},
				}}, nil
			},
			"stream-in": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{
					ID:         "stream-in",
					StreamPick: &files.StreamPick{Title: "Stream open", Extensions: []string{".bin"}, MaxBytes: 1024},
				}}, nil
			},
			"stream-out": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
				payload := []byte("stream:" + req.Values["body"])
				return nativeui.Result{Files: &nativeui.FileRequest{
					ID: "stream-out",
					StreamExport: &files.StreamExport{
						Name:      "stream-out.bin",
						MediaType: "application/octet-stream",
						Open: func(context.Context) (io.ReadCloser, error) {
							return io.NopCloser(bytes.NewReader(payload)), nil
						},
					},
				}}, nil
			},
			"folder": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "folder", Commit: true, FolderPick: &files.FolderPick{
					Title: "Choose folder", Extensions: []string{".css"}, Recursive: true, MaxFiles: 2, MaxBytes: 6, MaxTotalBytes: 11,
				}}}, nil
			},
			"multi": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{
					ID:        "multi",
					MultiPick: &files.MultiPick{Title: "Multi open", Extensions: []string{".txt"}, MaxFiles: 3, MaxBytes: 1024, MaxTotalBytes: 2048},
				}}, nil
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
	if err != nil {
		t.Fatal(err)
	}
	backend, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}

	binding := nativeframe.App{
		Name:  "Portal",
		ID:    "dev.example.portal",
		Root:  app.Root,
		Start: func(string) error { return nil },
		Stop:  func() error { return nil },
		Command: func(payload string) (string, error) {
			commandPayloads = append(commandPayloads, payload)
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
				t.Fatal(err)
			}
			if cmd.Kind == "file-result" && fileResultTimeout != "" {
				if timedOutTicket != "" || cmd.FileResult.Status != nativeui.EffectCompleted || filebridge.Check(cmd.FileID) != nil {
					t.Fatalf("expected one successful folder delivery attempt, got %+v", cmd)
				}
				timedOutTicket, timedOutRequest = cmd.FileID, cmd.RequestID
				checkFolderSnapshots(t, dataDir, 2)
				switch fileResultTimeout {
				case "during dispatch":
					go func() {
						_, err := backend.CommandJSON(t.Context(), payload)
						folderDone <- err
					}()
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
				if cmd.Kind != "complete" {
					t.Fatalf("unexpected command while settling the folder result: %s", cmd.Kind)
				}
				if cmd.RequestID != timedOutRequest || cmd.FileID != timedOutTicket {
					t.Fatalf("completion changed request or ticket: %+v", cmd)
				}
				result, err := backend.CommandJSON(context.Background(), payload)
				var reply nativeui.Reply
				if err := json.Unmarshal([]byte(result), &reply); err != nil {
					t.Fatal(err)
				}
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

	nextURIs := []string{}
	chooser := newPortalFileChooser(context.Background(), func(context.Context) (portalRequestClient, error) {
		uris := slices.Clone(nextURIs)
		fake := newFakePortalRequest(":1.90")
		reply := func(req *fakePortalRequest, expected string) {
			req.responses <- portalResponse{Path: expected, Code: portalResponseSuccess, URIs: uris, HasURIs: true}
		}
		fake.onOpen = reply
		fake.onSave = reply
		return fake, nil
	})
	chooser.resolvePath = func(decoded string) string {
		if realPath, ok := virtualFiles[path.Clean(decoded)]; ok {
			return realPath
		}
		return decoded
	}

	inline := func(work func() func()) { work()() }
	var retrySettlement func()
	noTimer := func(_ time.Duration, fire func()) func() bool {
		if fileResultTimeout == "during dispatch" {
			retrySettlement = fire
		}
		return func() bool { return true }
	}
	h := &screensHarness{t: t}
	h.w = newScreensWithFileDialogs(binding, dataDir, inline, noTimer, chooser.dialogs(3), nil)
	t.Cleanup(func() {
		chooser.close()
		_ = h.w.controller.Shutdown()
	})
	h.refresh()

	if gotContract.Capabilities[nativeui.CapabilityFiles] != nativeui.SupportAvailable ||
		gotContract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileStreamOperation) != nativeui.SupportAvailable ||
		gotContract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileMultiImportOperation) != nativeui.SupportAvailable {
		t.Fatalf("portal capabilities missing: %+v", gotContract)
	}
	if gotContract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileFolderImportOperation) != nativeui.SupportAvailable {
		t.Fatal("FileChooser v3 did not advertise folder import")
	}

	runAction := func(actionID string, uris ...string) {
		t.Helper()
		nextURIs = uris
		h.w.controller.Action(0, actionID)
		// Wait for the async portal chooser goroutine to post back, then drain.
		h.w.fileWorkers.Wait()
		h.refresh()
		h.w.fileWorkers.Wait()
		h.refresh()
	}

	h.typeInto("pane0-field-body", "draft body")

	runAction("pick", toURI("/virtual/note.txt"))
	if importedDoc == nil || importedDoc.Name != "note.txt" || string(importedDoc.Data) != "hello portal" {
		t.Fatalf("bounded pick got %+v", importedDoc)
	}

	runAction("export", toURI("/virtual/exported.txt"))
	if got, err := os.ReadFile(savePath); err != nil || string(got) != "draft body" {
		t.Fatalf("bounded export wrote %q (%v)", got, err)
	}

	runAction("stream-in", toURI("/virtual/stream.bin"))
	if streamedBody != "streamed payload" {
		t.Fatalf("stream import got %q", streamedBody)
	}

	runAction("stream-out", toURI("/virtual/stream-out.bin"))
	if got, err := os.ReadFile(streamOutPath); err != nil || string(got) != "stream:draft body" {
		t.Fatalf("stream export wrote %q (%v)", got, err)
	}

	runAction("multi", toURI("/virtual/two.txt"), toURI("/virtual/one.txt"))
	if !slices.Equal(multiNames, []string{"two.txt", "one.txt"}) || !slices.Equal(multiBodies, []string{"second", "first"}) {
		t.Fatalf("multi-import got names=%v bodies=%v", multiNames, multiBodies)
	}

	for _, timing := range []string{"before dispatch", "after dispatch", "during dispatch"} {
		folderCalls, folderNames = 0, nil
		fileResultTimeout, timedOutTicket = timing, ""
		runAction("folder", "file://LOCALHOST/virtual/folder")
		if timing == "during dispatch" {
			if timedOutTicket == "" {
				t.Fatal("folder result was never dispatched")
			}
			controller := h.w.controller
			if !controller.Busy() || retrySettlement == nil {
				t.Fatal("active folder result did not retain its completion")
			}
			retrySettlement()
			h.refresh()
			retry := controller.Frame(false).Panes[0].Primary
			if retry == nil || retry.Label != "Check result" {
				t.Fatalf("missing action to check a pending file result: %+v", retry)
			}
			controller.Action(0, retry.ID)
			unblockFolder()
			if err := <-folderDone; err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(completions, []string{"pending", "pending", "pending"}) {
				t.Fatalf("retry while the handler ran: %v", completions)
			}
			controller.Complete()
			retrySettlement() // A delayed timer must not repeat the manual check.
			h.refresh()
			controller.Complete() // A settled receipt is no longer retryable.
			if !slices.Equal(completions, []string{"pending", "pending", "pending", "ok"}) || controller.Busy() || controller.Frame(false).Panes[0].Primary != nil {
				t.Fatalf("settlement after the handler returned: %v", completions)
			}
		}
		want := 1
		if timing == "before dispatch" {
			want = 0
		}
		if timedOutTicket == "" || filebridge.Check(timedOutTicket) == nil || folderCalls != want || len(folderNames) != 2*want {
			t.Fatalf("timeout %s: ticket=%q, calls=%d, handles=%v", timing, timedOutTicket, folderCalls, folderNames)
		}
		checkFolderSnapshots(t, dataDir, 0)
		fileResultTimeout, folderNames = "", nil
		importedDoc = nil
		runAction("pick", toURI("/virtual/note.txt"))
		if importedDoc == nil || string(importedDoc.Data) != "hello portal" {
			t.Fatalf("ordinary picker after timeout %s: got %+v", timing, importedDoc)
		}
		runAction("folder", "file://LOCALHOST/virtual/folder")
		if folderCalls != want+1 || !slices.Equal(folderNames, []string{"a.css", "sub/b.c\u017fs"}) {
			t.Fatalf("next picker after timeout %s: calls=%d, handles=%v", timing, folderCalls, folderNames)
		}
		checkFolderSnapshots(t, dataDir, 0)
	}
	// Host filesystem paths must never cross into the Go runtime protocol.
	for _, payload := range commandPayloads {
		if strings.Contains(payload, inputDir) || strings.Contains(payload, "/virtual/") || strings.Contains(payload, "file://") || strings.Contains(payload, "a.css") {
			t.Fatalf("host path leaked into command protocol: %s", payload)
		}
	}
	if state, _ := h.w.controller.State(0); !state.Dirty || state.Values["body"] != "draft body" {
		t.Fatalf("editor draft was not preserved across portal operations: %+v", state)
	}
	if entries, err := os.ReadDir(dataDir); err != nil || len(entries) != 0 {
		t.Fatalf("scratch files left behind: %v, %v", entries, err)
	}

	// Supersede the revision after copying, before the worker posts its result.
	nextURIs = []string{"file:///virtual/folder"}
	h.w.controller.Action(0, "folder")
	h.w.fileWorkers.Wait()
	var complete func()
	h.w.run = func(work func() func()) { complete = work() }
	h.w.drain()
	if complete == nil {
		t.Fatal("folder copy did not start")
	}
	h.w.controller.Edit(0, "body", "new draft")
	complete()
	h.w.drain()
	if len(folderNames) != 2 || filebridge.Check(h.w.fileTransfer) == nil {
		t.Fatal("stale folder selection settled")
	}
	if entries, err := os.ReadDir(dataDir); err != nil || len(entries) != 0 {
		t.Fatalf("stale snapshots = %v, %v", entries, err)
	}
	if state, _ := h.w.controller.State(0); state.Values["body"] != "new draft" {
		t.Fatal("stale folder replaced newer edits")
	}

	// Teardown via runWindow while an async portal dialog is blocked must
	// call Request.Close and return promptly without hanging.
	opened := make(chan struct{})
	closedReq := make(chan string, 1)
	blockChooser := newPortalFileChooser(context.Background(), func(context.Context) (portalRequestClient, error) {
		fake := newFakePortalRequest(":1.99")
		fake.onOpen = func(*fakePortalRequest, string) { close(opened) }
		fake.onClose = func(reqPath string) { closedReq <- reqPath }
		return fake, nil
	})
	blockChooser.newToken = func() (string, error) { return "tok_teardown", nil }

	teardownScreen := newScreensWithFileDialogs(binding, t.TempDir(), nil, noTimer, blockChooser.dialogs(1), nil)
	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() {
		runDone <- teardownScreen.runWindow(ctx, func(runCtx context.Context, view func() View, _ <-chan struct{}) error {
			view()
			teardownScreen.File(nativeui.FileRequest{
				Pick: &files.Pick{Title: "Open", MaxBytes: 16},
			}, func(nativeui.FileResult) {})
			<-opened
			<-runCtx.Done()
			return nil
		})
	}()

	select {
	case <-opened:
	case <-time.After(5 * time.Second):
		t.Fatal("teardown test portal dialog did not open")
	}
	cancel()

	select {
	case err := <-runDone:
		if err != nil {
			t.Fatalf("runWindow returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("runWindow hung while closing an active portal dialog")
	}
	select {
	case reqPath := <-closedReq:
		if reqPath != "/org/freedesktop/portal/desktop/request/1_99/tok_teardown" {
			t.Fatalf("CloseRequest path = %q", reqPath)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("runWindow teardown did not call org.freedesktop.portal.Request.Close")
	}
}
