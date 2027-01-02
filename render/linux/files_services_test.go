package linux

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/media"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

type fakeDialogHandle struct{ cancelled atomic.Bool }

func (h *fakeDialogHandle) Cancel() { h.cancelled.Store(true) }

type fakeProgressHandle struct {
	mu       sync.Mutex
	stopping int
	closed   int
	onCancel func()
}

func (p *fakeProgressHandle) Stopping() { p.mu.Lock(); p.stopping++; p.mu.Unlock() }

func (p *fakeProgressHandle) Close() { p.mu.Lock(); p.closed++; p.mu.Unlock() }

func inlineRun(work func() func()) { work()() }

func mustWriteFile(t *testing.T, path string, data []byte) {
	t.Helper()
	mustErr(t, os.WriteFile(path, data, 0o600))
}

func makeBoundApp(t *testing.T, name, id string, routes ...nativeui.Route) (*nativeui.App, *nativeui.Runtime, nativeframe.App) {
	t.Helper()
	app, err := nativeui.New("/", routes...)
	mustErr(t, err)
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	mustErr(t, err)
	bound := nativeframe.App{
		Name: name, ID: id, Start: func(string) error { return nil }, Stop: func() error { return nil }, Root: app.Root,
		Command: func(payload string) (string, error) { return rt.CommandJSON(context.Background(), payload) },
	}
	return app, rt, bound
}

func TestBuildFileFilterAndDialogSpec(t *testing.T) {
	if got := buildFileFilter(nil); got != nil {
		t.Fatalf("empty extensions returned filter %+v", got)
	}
	filter := buildFileFilter([]string{".TXT", ".md", ".txt", ".Pdf"})
	mustErrIf(t, filter == nil || !slices.Equal(filter.Suffixes, []string{"txt", "md", "pdf"}) ||
		!slices.Equal(filter.Patterns, []string{"*.txt", "*.md", "*.pdf"}) || filter.Name != "*.txt, *.md, *.pdf",
		"unexpected filter: %+v", filter)
	spec, title, status := buildFileDialogSpec(nativeui.FileRequest{
		ID: "open", StreamPick: &files.StreamPick{Title: "Open archive", Extensions: []string{".BIN", ".tar"}, MaxBytes: 1024},
	}, true)
	mustErrIf(t, status != nativeui.EffectCompleted || spec.Kind != fileDialogOpen || spec.Title != "Open archive" ||
		title != "Importing file" || spec.AllowAll || spec.Filter == nil || !slices.Equal(spec.Filter.Patterns, []string{"*.bin", "*.tar"}),
		"unexpected open spec: spec=%+v title=%q status=%s", spec, title, status)
	spec, title, status = buildFileDialogSpec(nativeui.FileRequest{
		ID: "save", StreamExport: &files.StreamExport{Name: "Report.PDF", MediaType: "application/pdf"},
	}, true)
	mustErrIf(t, status != nativeui.EffectCompleted || spec.Kind != fileDialogSave || spec.SuggestedName != "Report.PDF" ||
		title != "Exporting file" || !spec.AllowAll || spec.Filter == nil || !slices.Equal(spec.Filter.Patterns, []string{"*.pdf"}),
		"unexpected save spec: spec=%+v title=%q status=%s", spec, title, status)
	spec, _, status = buildFileDialogSpec(nativeui.FileRequest{
		ID: "save", StreamExport: &files.StreamExport{Name: "README", MediaType: "text/plain"},
	}, true)
	mustErrIf(t, status != nativeui.EffectCompleted || spec.Filter != nil || spec.SuggestedName != "README", "unexpected extensionless save spec: %+v status=%s", spec, status)
	for _, tc := range []struct {
		name string
		req  nativeui.FileRequest
		want nativeui.EffectStatus
	}{
		{"multi-pick", nativeui.FileRequest{ID: "multi", MultiPick: &files.MultiPick{Title: "Open", MaxFiles: 2, MaxBytes: 16, MaxTotalBytes: 32}}, nativeui.EffectCompleted},
		{"folder-pick", nativeui.FileRequest{ID: "folder", FolderPick: &files.FolderPick{Title: "Folder", MaxFiles: 2, MaxBytes: 16, MaxTotalBytes: 32}}, nativeui.EffectCompleted},
		{"document-scan", nativeui.FileRequest{ID: "scan", DocumentScan: &files.DocumentScan{MaxPages: 2, MaxBytes: 16}}, nativeui.EffectUnsupported},
		{"ambiguous", nativeui.FileRequest{ID: "both", StreamPick: &files.StreamPick{Title: "Open", MaxBytes: 16}, StreamExport: &files.StreamExport{Name: "a.txt", MediaType: "text/plain"}}, nativeui.EffectFailed},
		{"traversal", nativeui.FileRequest{ID: "bad-name", StreamExport: &files.StreamExport{Name: "../escape.txt", MediaType: "text/plain"}}, nativeui.EffectFailed},
	} {
		if _, _, got := buildFileDialogSpec(tc.req, true); got != tc.want {
			t.Fatalf("%s status = %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestGTKCapabilityAdvertisementAndLegacyHelloDowngrade(t *testing.T) {
	homeRoute := nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Home", Text: "Ready"}, nil
	}}
	runHello := func(t *testing.T, withFiles, rejectOps bool) (*nativeframe.Controller, []*nativeui.Hello) {
		t.Helper()
		_, rt, bound := makeBoundApp(t, "GTK", "dev.gofastr.gtk", homeRoute)
		var hellos []*nativeui.Hello
		bound.Command = func(payload string) (string, error) {
			var cmd nativeui.Command
			mustErr(t, json.Unmarshal([]byte(payload), &cmd))
			if cmd.Kind == "hello" {
				hellos = append(hellos, cmd.Hello)
				if rejectOps && len(cmd.Hello.Operations) > 0 {
					return "", errors.New("nativeui: invalid command")
				}
			}
			return rt.CommandJSON(context.Background(), payload)
		}
		var surf nativeframe.Surface = &surface{}
		if withFiles {
			surf = newFileSurface(&surface{}, newFileManager(fileHost{dir: t.TempDir()}))
		}
		c := nativeframe.NewController(rendererFor(withFiles), bound, surf, inlineRun)
		c.Start(t.TempDir())
		return c, hellos
	}
	t.Run("with file chooser advertises files/v1 stream drop multi-import and folder-import", func(t *testing.T) {
		c, hellos := runHello(t, true, false)
		if !c.Started() || len(hellos) == 0 {
			t.Fatalf("controller did not start: started=%t hellos=%+v", c.Started(), hellos)
		}
		got := hellos[0]
		mustErrIf(t, got.Renderer != RendererName || got.Capabilities[nativeui.CapabilityFiles] != nativeui.SupportAvailable ||
			!slices.Equal(got.Operations[nativeui.CapabilityFiles], []string{
				nativeui.FileStreamOperation, nativeui.FileDropOperation, nativeui.FileMultiImportOperation, nativeui.FileFolderImportOperation,
			}),
			"unexpected hello: %+v", got)
	})
	t.Run("without file chooser omits files/v1 and stream", func(t *testing.T) {
		c, hellos := runHello(t, false, false)
		if !c.Started() || len(hellos) == 0 {
			t.Fatalf("controller did not start: started=%t hellos=%+v", c.Started(), hellos)
		}
		if _, ok := hellos[0].Capabilities[nativeui.CapabilityFiles]; ok || len(hellos[0].Operations) != 0 {
			t.Fatalf("unexpected files advertisement without chooser: %+v", hellos[0])
		}
	})
	t.Run("legacy runtime rejecting operations downgrades cleanly", func(t *testing.T) {
		c, hellos := runHello(t, true, true)
		if !c.Started() || len(hellos) != 2 || len(hellos[0].Operations[nativeui.CapabilityFiles]) == 0 || len(hellos[1].Operations) != 0 {
			t.Fatalf("expected legacy downgrade: started=%t hellos=%+v", c.Started(), hellos)
		}
	})
}

func TestStreamFilesOpenAndSaveRoundTripNoPathLeak(t *testing.T) {
	workDir, privateDir := t.TempDir(), t.TempDir()
	inputPath, outputPath := filepath.Join(workDir, "secret-input-dir-payload.bin"), filepath.Join(workDir, "secret-output-target.bin")
	payload := bytes.Repeat([]byte{0x41, 0x9f, 0x00, 0xee, 0x2b}, 260_003)
	mustWriteFile(t, inputPath, payload)
	mustWriteFile(t, outputPath, []byte("prior destination"))
	var snapshot *files.Handle
	var savedDraft string
	defer func() { snapshot.Close() }()
	form := &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Label: "Body", Kind: "multiline", Value: "initial"}}}
	_, rt, bound := makeBoundApp(t, "Files", "dev.gofastr.files",
		nativeui.Route{
			Path: "/",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Main", Form: form, Actions: []nativeui.Action{{ID: "open-sheet", Label: "Sheet"}}}, nil
			},
			Actions: map[string]nativeui.Handle{"open-sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/files"}}, nil
			}},
		},
		nativeui.Route{
			Path: "/files",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Files", Form: form, Actions: []nativeui.Action{{ID: "import", Label: "Import"}, {ID: "export", Label: "Export", Primary: true}}}, nil
			},
			Actions: map[string]nativeui.Handle{
				"import": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Files: &nativeui.FileRequest{ID: "import", StreamPick: &files.StreamPick{Title: "Choose archive", Extensions: []string{".BIN"}, MaxBytes: 2 << 20}}}, nil
				},
				"export": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Files: &nativeui.FileRequest{ID: "export", StreamExport: &files.StreamExport{Name: "exported.bin", MediaType: "application/octet-stream", Open: func(context.Context) (io.ReadCloser, error) { return snapshot.Open() }}}}, nil
				},
			},
			Files: map[string]nativeui.FileRespond{"import": func(_ context.Context, req nativeui.Request, res nativeui.FileResult) (nativeui.Result, error) {
				snapshot, savedDraft = res.Handle, req.Values["body"]
				return nativeui.Result{Announcement: "Imported"}, nil
			}},
		},
	)
	var wireLog []string
	var outcomes []nativeui.EffectStatus
	bound.Command = func(payload string) (string, error) {
		wireLog = append(wireLog, payload)
		var cmd nativeui.Command
		mustErr(t, json.Unmarshal([]byte(payload), &cmd))
		if cmd.Kind == "file-result" && cmd.FileResult != nil {
			outcomes = append(outcomes, cmd.FileResult.Status)
			mustErrLogIf(t, cmd.FileResult.File != nil, "stream file-result unexpectedly carried inline file data: %s", payload)
		}
		reply, err := rt.CommandJSON(context.Background(), payload)
		wireLog = append(wireLog, reply)
		return reply, err
	}
	activeOwner := fileOwner{id: 1}
	var seenOwners []fileOwner
	var seenSpecs []fileDialogSpec
	var nextChoice string
	var nextStatus nativeui.EffectStatus
	mgr := newFileManager(fileHost{
		dir:         privateDir,
		activeOwner: func() (fileOwner, bool) { return activeOwner, true },
		openDialog: func(owner fileOwner, spec fileDialogSpec, done func(string, nativeui.EffectStatus)) fileDialogHandle {
			seenOwners, seenSpecs = append(seenOwners, owner), append(seenSpecs, spec)
			done(nextChoice, nextStatus)
			return &fakeDialogHandle{}
		},
		showProgress: func(fileOwner, string, func()) fileProgressHandle { return &fakeProgressHandle{} },
		post:         func(fn func()) { fn() },
		run:          func(fn func()) { fn() },
	})
	c := nativeframe.NewController(rendererFor(true), bound, newFileSurface(&surface{}, mgr), inlineRun)
	c.Start(privateDir)
	c.Action(0, "open-sheet")
	activeOwner = fileOwner{sheet: true, id: 7}
	c.Edit(1, "body", "sheet draft")
	nextChoice, nextStatus = "", nativeui.EffectCancelled
	c.Action(1, "import")
	nextChoice, nextStatus = inputPath, nativeui.EffectCompleted
	c.Action(1, "import")
	mustErrIf(t, snapshot == nil || snapshot.Info().Name != filepath.Base(inputPath) || snapshot.Info().Size != int64(len(payload)) || savedDraft != "sheet draft",
		"imported handle=%v draft=%q", snapshot, savedDraft)
	mustErr(t, os.Remove(inputPath))
	nextChoice, nextStatus = outputPath, nativeui.EffectCompleted
	c.Action(1, "export")
	if written, err := os.ReadFile(outputPath); err != nil || sha256.Sum256(written) != sha256.Sum256(payload) {
		t.Fatalf("saved file mismatch: len=%d err=%v", len(written), err)
	}
	mustErrIf(t, !slices.Equal(outcomes, []nativeui.EffectStatus{nativeui.EffectCancelled, nativeui.EffectCompleted, nativeui.EffectCompleted}) ||
		len(seenOwners) != 3 || seenOwners[0] != activeOwner || seenOwners[1] != activeOwner || seenOwners[2] != activeOwner ||
		seenSpecs[2].Kind != fileDialogSave || seenSpecs[2].SuggestedName != "exported.bin",
		"outcomes=%v owners=%+v spec=%+v", outcomes, seenOwners, seenSpecs)
	for _, entry := range wireLog {
		for _, forbidden := range []string{workDir, privateDir, inputPath, outputPath, filepath.ToSlash(workDir)} {
			mustErrIf(t, strings.Contains(entry, forbidden), "raw OS path %q leaked into wire message: %s", forbidden, entry)
		}
	}
	if state, ok := c.State(1); !ok || !state.Dirty || state.Values["body"] != "sheet draft" {
		t.Fatalf("sheet draft was lost: %+v", state)
	}
	mustErr(t, snapshot.Close())
	if entries, err := os.ReadDir(privateDir); err != nil || len(entries) != 0 {
		t.Fatalf("scratch files remained after Close: %v, %v", entries, err)
	}
}

func TestStreamImportRejectsOversizedNonRegularSymlinkAndMissing(t *testing.T) {
	workDir := t.TempDir()
	oversized, target, symlink := filepath.Join(workDir, "big.txt"), filepath.Join(workDir, "real.txt"), filepath.Join(workDir, "link.txt")
	mustWriteFile(t, oversized, []byte("1234567890"))
	mustWriteFile(t, target, []byte("ok"))
	symlinkCreated := os.Symlink(target, symlink) == nil
	for _, tc := range []struct {
		name, path string
		skip       bool
	}{
		{"oversized", oversized, false}, {"directory", workDir, false},
		{"missing", filepath.Join(workDir, "missing.txt"), false}, {"empty path", "", false},
		{"symlink", symlink, !symlinkCreated},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.skip {
				t.Skip("OS did not permit creating symlink fixture")
			}
			privateDir, id := t.TempDir(), "gtk-"+tc.name
			transfer := filebridge.ClaimImport(id, 4, func(string, string) error { return nil })
			defer filebridge.Release(id)
			mgr := newFileManager(fileHost{
				dir:         privateDir,
				activeOwner: func() (fileOwner, bool) { return fileOwner{id: 1}, true },
				openDialog: func(_ fileOwner, _ fileDialogSpec, done func(string, nativeui.EffectStatus)) fileDialogHandle {
					done(tc.path, nativeui.EffectCompleted)
					return &fakeDialogHandle{}
				},
				post: func(fn func()) { fn() },
				run:  func(fn func()) { fn() },
			})
			var got []nativeui.EffectStatus
			mgr.StreamFile(id, nativeui.FileRequest{ID: "open", StreamPick: &files.StreamPick{Title: "Open", MaxBytes: 4}}, func(res nativeui.FileResult) { got = append(got, res.Status) })
			mgr.wait()
			if !slices.Equal(got, []nativeui.EffectStatus{nativeui.EffectFailed}) || filebridge.Check(id) == nil {
				t.Fatalf("%s: outcomes=%v bridgeLive=%t", tc.name, got, filebridge.Check(id) == nil)
			}
			if h := transfer.TakeImport(); h != nil {
				h.Close()
				t.Fatalf("%s: rejected input published a handle", tc.name)
			}
			if entries, err := os.ReadDir(privateDir); err != nil || len(entries) != 0 {
				t.Fatalf("%s: scratch files remained: %v, %v", tc.name, entries, err)
			}
		})
	}
}

func TestControllerCloseSettlesFileBeforeLeaving(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		sheet, copying, keepEd bool
	}{
		{name: "window chooser"},
		{name: "window copy", copying: true, keepEd: true},
		{name: "sheet chooser", sheet: true, keepEd: true},
		{name: "sheet copy", sheet: true, copying: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			form := &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Label: "Body", Kind: "text"}}}
			fileScreen := func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Editor", Form: form, Actions: []nativeui.Action{{ID: "sheet", Label: "Open sheet"}, {ID: "save", Label: "Save file"}}}, nil
			}
			actions := map[string]nativeui.Handle{
				"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/sheet"}}, nil
				},
				"save": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Files: &nativeui.FileRequest{ID: "save", StreamExport: &files.StreamExport{
						Name: "out.txt", MediaType: "text/plain",
						Open: func(context.Context) (io.ReadCloser, error) {
							return io.NopCloser(strings.NewReader("replacement")), nil
						},
					}}}, nil
				},
			}
			_, rt, bound := makeBoundApp(t, "Files", "", nativeui.Route{Path: "/", Screen: fileScreen, Actions: actions},
				nativeui.Route{Path: "/sheet", Screen: fileScreen, Actions: actions})
			var steps []string
			var outcome nativeui.EffectStatus
			bound.Command = func(payload string) (string, error) {
				var cmd nativeui.Command
				mustErr(t, json.Unmarshal([]byte(payload), &cmd))
				steps = append(steps, cmd.Kind)
				if cmd.FileResult != nil {
					outcome = cmd.FileResult.Status
				}
				return rt.CommandJSON(t.Context(), payload)
			}
			dialog, progress := &fakeDialogHandle{}, &fakeProgressHandle{}
			var choose func(string, nativeui.EffectStatus)
			var worker func()
			dir := t.TempDir()
			dest := filepath.Join(dir, "out.txt")
			mustWriteFile(t, dest, []byte("original"))
			mgr := newFileManager(fileHost{
				dir:         dir,
				activeOwner: func() (fileOwner, bool) { return fileOwner{sheet: tc.sheet, id: 1}, true },
				openDialog: func(_ fileOwner, _ fileDialogSpec, done func(string, nativeui.EffectStatus)) fileDialogHandle {
					choose = done
					return dialog
				},
				showProgress: func(fileOwner, string, func()) fileProgressHandle { return progress },
				run:          func(fn func()) { worker = fn },
			})
			surf := &recorder{keep: "discard"}
			if tc.keepEd {
				surf.keep = ""
			}
			c := nativeframe.NewController(rendererFor(true), bound, newFileSurface(surf, mgr), inlineRun)
			c.Start(dir)
			t.Cleanup(func() { c.Shutdown() })
			level := 0
			if tc.sheet {
				c.Action(0, "sheet")
				level = 1
			}
			c.Edit(level, "body", "unsaved")
			c.Action(level, "save")
			if choose == nil || !c.Busy() {
				t.Fatalf("file chooser did not open: %v", surf.alerts)
			}
			id := mgr.active.id
			t.Cleanup(func() { filebridge.Release(id) })
			if tc.copying {
				choose(dest, nativeui.EffectCompleted)
				mustErrIf(t, worker == nil, "copy did not start")
			}
			steps = nil
			closed, declined := false, false
			if tc.sheet {
				c.CloseSheet()
			} else {
				c.CloseWithCancel(func() { closed = true }, func() { declined = true })
			}
			if tc.copying {
				mustErrLogIf(t, progress.stopping != 1 || closed || declined || (c.Frame(false).Sheet != nil) != tc.sheet || len(steps) != 0,
					"close before copy settled: stopping=%d closed=%t declined=%t commands=%v", progress.stopping, closed, declined, steps)
				worker()
			} else {
				mustErrLogIf(t, !dialog.cancelled.Load(), "close did not cancel chooser")
				choose(dest, nativeui.EffectCompleted)
				mustErrIf(t, worker != nil, "late chooser result started a copy")
			}
			wantSteps := []string{"file-result", "complete", "render-media"}
			if tc.sheet {
				wantSteps = append(wantSteps, "render-media")
			}
			wantSteps = append(wantSteps, "leave")
			if !tc.keepEd {
				wantSteps = append(wantSteps, "leave")
			}
			mustErrLogIf(t, len(steps) < len(wantSteps) || !slices.Equal(steps[:len(wantSteps)], wantSteps), "commands %v, want prefix %v", steps, wantSteps)
			if outcome != nativeui.EffectCancelled || surf.asked != 1 || declined != (!tc.sheet && tc.keepEd) ||
				closed != (!tc.sheet && !tc.keepEd) || (c.Frame(false).Sheet != nil) != (tc.sheet && tc.keepEd) || c.Busy() || filebridge.Check(id) == nil {
				t.Errorf("close after settlement: outcome=%q prompts=%d closed=%t declined=%t busy=%t", outcome, surf.asked, closed, declined, c.Busy())
			}
			if tc.keepEd {
				if state, ok := c.State(level); !ok || !state.Dirty || state.Values["body"] != "unsaved" {
					t.Errorf("draft after keeping the window open: %+v", state)
				}
			}
			if got, err := os.ReadFile(dest); err != nil || string(got) != "original" {
				t.Fatalf("destination = %q, %v", got, err)
			}
		})
	}
}

func TestBoundedSaveOwnerLoss(t *testing.T) {
	for _, tc := range []struct {
		name       string
		commit     bool
		wantStatus nativeui.EffectStatus
		wantData   string
	}{
		{name: "before commit", wantStatus: nativeui.EffectCancelled, wantData: "original"},
		{name: "after commit", commit: true, wantStatus: nativeui.EffectCompleted, wantData: "replacement"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			dest := filepath.Join(dir, "out.txt")
			mustWriteFile(t, dest, []byte("original"))
			owner := fileOwner{sheet: true, id: 1}
			var worker, posted func()
			mgr := newFileManager(fileHost{
				activeOwner: func() (fileOwner, bool) { return owner, true },
				openDialog: func(_ fileOwner, _ fileDialogSpec, done func(string, nativeui.EffectStatus)) fileDialogHandle {
					done(dest, nativeui.EffectCompleted)
					return &fakeDialogHandle{}
				},
				run:  func(fn func()) { worker = fn },
				post: func(fn func()) { posted = fn },
			})
			var outcome nativeui.FileResult
			mgr.File(nativeui.FileRequest{Export: &files.Document{Name: "out.txt", MediaType: "text/plain", Data: []byte("replacement")}}, func(result nativeui.FileResult) { outcome = result })
			mustErrIf(t, worker == nil, "copy did not start")
			if tc.commit {
				worker()
			}
			mgr.ownerLost(owner)
			if !tc.commit {
				worker()
			}
			mustErrIf(t, posted == nil, "worker did not post a result")
			posted()
			mustErrLogIf(t, outcome.Status != tc.wantStatus, "save outcome = %q, want %q", outcome.Status, tc.wantStatus)
			if got, err := os.ReadFile(dest); err != nil || string(got) != tc.wantData {
				t.Errorf("destination = %q, %v, want %q", got, err, tc.wantData)
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
				t.Errorf("destination directory = %v, %v", entries, err)
			}
		})
	}
}

func TestStreamCancelViaProgressWindowCloseAndSheetCloseJoinsWorkers(t *testing.T) {
	t.Run("progress cancel stops export and preserves destination", func(t *testing.T) {
		dir := t.TempDir()
		dest := filepath.Join(dir, "out.bin")
		mustWriteFile(t, dest, []byte("keep-me"))
		id, readStarted := t.Name(), make(chan struct{})
		var sourceClosed atomic.Int32
		filebridge.ClaimExport(id, func(ctx context.Context) (io.ReadCloser, error) {
			return &blockingSource{ctx: ctx, started: readStarted, closed: &sourceClosed}, nil
		})
		defer filebridge.Release(id)
		uiQueue := make(chan func(), 8)
		var prog *fakeProgressHandle
		mgr := newFileManager(fileHost{
			dir:         t.TempDir(),
			activeOwner: func() (fileOwner, bool) { return fileOwner{id: 1}, true },
			openDialog: func(_ fileOwner, _ fileDialogSpec, done func(string, nativeui.EffectStatus)) fileDialogHandle {
				done(dest, nativeui.EffectCompleted)
				return &fakeDialogHandle{}
			},
			showProgress: func(_ fileOwner, _ string, onCancel func()) fileProgressHandle {
				prog = &fakeProgressHandle{onCancel: onCancel}
				return prog
			},
			post: func(fn func()) { uiQueue <- fn },
		})
		var got []nativeui.EffectStatus
		mgr.StreamFile(id, nativeui.FileRequest{ID: "export", StreamExport: &files.StreamExport{Name: "out.bin", MediaType: "application/octet-stream"}}, func(res nativeui.FileResult) {
			got = append(got, res.Status)
		})
		<-readStarted
		mustErrIf(t, prog == nil, "progress dialog was not shown")
		prog.onCancel()
		mustErrIf(t, prog.stopping != 1, "expected Stopping() once, got %d", prog.stopping)
		select {
		case fn := <-uiQueue:
			fn()
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for worker completion")
		}
		mgr.wait()
		if !slices.Equal(got, []nativeui.EffectStatus{nativeui.EffectCancelled}) || prog.closed != 1 || sourceClosed.Load() != 1 {
			t.Fatalf("outcomes=%v closed=%d sourceClosed=%d", got, prog.closed, sourceClosed.Load())
		}
		if data, err := os.ReadFile(dest); err != nil || string(data) != "keep-me" {
			t.Fatalf("destination corrupted: %q %v", data, err)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
			t.Fatalf("temporary export file leaked: %v %v", entries, err)
		}
	})
	t.Run("sheet close cancels chooser and discards late dialog result", func(t *testing.T) {
		sheetOwner, id := fileOwner{sheet: true, id: 2}, t.Name()
		filebridge.ClaimImport(id, 1024, func(string, string) error { return nil })
		defer filebridge.Release(id)
		var dialog *fakeDialogHandle
		var fireDialog func(string, nativeui.EffectStatus)
		workerRan := false
		mgr := newFileManager(fileHost{
			dir:         t.TempDir(),
			activeOwner: func() (fileOwner, bool) { return sheetOwner, true },
			openDialog: func(_ fileOwner, _ fileDialogSpec, done func(string, nativeui.EffectStatus)) fileDialogHandle {
				dialog, fireDialog = &fakeDialogHandle{}, done
				return dialog
			},
			run: func(fn func()) { workerRan = true; fn() },
		})
		var got []nativeui.EffectStatus
		mgr.StreamFile(id, nativeui.FileRequest{ID: "open", StreamPick: &files.StreamPick{Title: "Open", MaxBytes: 1024}}, func(res nativeui.FileResult) {
			got = append(got, res.Status)
		})
		mgr.ownerLost(sheetOwner)
		mustErrIf(t, !dialog.cancelled.Load(), "native dialog was not cancelled when sheet closed")
		fireDialog("/should/never/be/opened", nativeui.EffectCompleted)
		if workerRan || !slices.Equal(got, []nativeui.EffectStatus{nativeui.EffectCancelled}) || filebridge.Check(id) == nil {
			t.Fatalf("workerRan=%t outcomes=%v bridgeLive=%t", workerRan, got, filebridge.Check(id) == nil)
		}
	})
	t.Run("window close cancels worker joins goroutine and discards late result", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			privateDir, dest := t.TempDir(), filepath.Join(t.TempDir(), "out.bin")
			mustWriteFile(t, dest, []byte("original"))
			id, readStarted := t.Name(), make(chan struct{})
			var workerFinished atomic.Bool
			var sourceClosed atomic.Int32
			filebridge.ClaimExport(id, func(ctx context.Context) (io.ReadCloser, error) {
				return &blockingSource{ctx: ctx, started: readStarted, closed: &sourceClosed, cancelled: func() {
					time.Sleep(time.Second)
					workerFinished.Store(true)
				}}, nil
			})
			defer filebridge.Release(id)
			var posted []func()
			var postMu sync.Mutex
			mgr := newFileManager(fileHost{
				dir:         privateDir,
				activeOwner: func() (fileOwner, bool) { return fileOwner{id: 1}, true },
				openDialog: func(_ fileOwner, _ fileDialogSpec, done func(string, nativeui.EffectStatus)) fileDialogHandle {
					done(dest, nativeui.EffectCompleted)
					return &fakeDialogHandle{}
				},
				showProgress: func(_ fileOwner, _ string, onCancel func()) fileProgressHandle {
					return &fakeProgressHandle{onCancel: onCancel}
				},
				post: func(fn func()) { postMu.Lock(); posted = append(posted, fn); postMu.Unlock() },
			})
			defer mgr.wait()
			var answered atomic.Int32
			mgr.StreamFile(id, nativeui.FileRequest{ID: "export", StreamExport: &files.StreamExport{Name: "out.bin", MediaType: "application/octet-stream"}}, func(nativeui.FileResult) { answered.Add(1) })
			<-readStarted
			mgr.closeAll()
			mustErrIf(t, !workerFinished.Load(), "closeAll returned before background worker finished")
			postMu.Lock()
			callbacks := slices.Clone(posted)
			postMu.Unlock()
			for _, fn := range callbacks {
				fn()
			}
			if answered.Load() != 0 || sourceClosed.Load() != 1 || filebridge.Check(id) == nil {
				t.Fatalf("after closeAll: answered=%d closed=%d bridgeLive=%t", answered.Load(), sourceClosed.Load(), filebridge.Check(id) == nil)
			}
			if data, err := os.ReadFile(dest); err != nil || string(data) != "original" {
				t.Fatalf("destination changed after window close: %q %v", data, err)
			}
		})
	})
}

func TestStreamExportCommitNotCancelledAfterRename(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "tmp"), filepath.Join(dir, "dst")
	mustWriteFile(t, src, []byte("final"))
	id := t.Name()
	filebridge.ClaimExport(id, func(context.Context) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("final")), nil })
	defer filebridge.Release(id)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	task := &fileTask{id: id, isStream: true, ctx: ctx, cancel: cancel}
	mustErrf(t, task.commitRename(func() error { return os.Rename(src, dst) }), "commitRename failed")
	mustErrIf(t, task.requestCancel() || !task.isCommitted(), "cancel should not overturn an already committed export")
	if data, err := os.ReadFile(dst); err != nil || string(data) != "final" {
		t.Fatalf("dst = %q %v", data, err)
	}
}

func TestFileManagerRejectsHiddenOrBusyOwnerAndSupportsBoundedDocuments(t *testing.T) {
	dialogOpened := false
	hiddenMgr := newFileManager(fileHost{
		dir:         t.TempDir(),
		activeOwner: func() (fileOwner, bool) { return fileOwner{}, false },
		openDialog: func(fileOwner, fileDialogSpec, func(string, nativeui.EffectStatus)) fileDialogHandle {
			dialogOpened = true
			return &fakeDialogHandle{}
		},
	})
	var hiddenStatus nativeui.EffectStatus
	hiddenMgr.StreamFile("id-hidden", nativeui.FileRequest{ID: "open", StreamPick: &files.StreamPick{Title: "Open", MaxBytes: 16}}, func(res nativeui.FileResult) { hiddenStatus = res.Status })
	mustErrIf(t, dialogOpened || hiddenStatus != nativeui.EffectCancelled, "hidden owner: dialogOpened=%t status=%s", dialogOpened, hiddenStatus)
	dir := t.TempDir()
	inPath, outPath := filepath.Join(dir, "note.txt"), filepath.Join(dir, "saved.txt")
	mustWriteFile(t, inPath, []byte("hello"))
	var chosen string
	mgr := newFileManager(fileHost{
		dir:         t.TempDir(),
		activeOwner: func() (fileOwner, bool) { return fileOwner{id: 1}, true },
		openDialog: func(_ fileOwner, _ fileDialogSpec, done func(string, nativeui.EffectStatus)) fileDialogHandle {
			done(chosen, nativeui.EffectCompleted)
			return &fakeDialogHandle{}
		},
		post: func(fn func()) { fn() },
		run:  func(fn func()) { fn() },
	})
	chosen = inPath
	var picked, saved nativeui.FileResult
	mgr.File(nativeui.FileRequest{ID: "pick", Pick: &files.Pick{Title: "Pick", Extensions: []string{".txt"}, MaxBytes: 64}}, func(res nativeui.FileResult) { picked = res })
	mustErrIf(t, picked.Status != nativeui.EffectCompleted || picked.File == nil || string(picked.File.Data) != "hello", "bounded pick = %+v", picked)
	chosen = outPath
	mgr.File(nativeui.FileRequest{ID: "export", Export: &files.Document{Name: "saved.txt", MediaType: "text/plain", Data: []byte("world")}}, func(res nativeui.FileResult) { saved = res })
	mustErrIf(t, saved.Status != nativeui.EffectCompleted, "bounded export = %+v", saved)
	if data, err := os.ReadFile(outPath); err != nil || string(data) != "world" {
		t.Fatalf("bounded export wrote %q %v", data, err)
	}
}

type blockingSource struct {
	ctx     context.Context
	started chan struct{}
	once    sync.Once
	closed  *atomic.Int32
	// cancelled runs on the reading worker once its context is cancelled.
	cancelled func()
}

func (s *blockingSource) Read([]byte) (int, error) {
	s.once.Do(func() { close(s.started) })
	<-s.ctx.Done()
	if s.cancelled != nil {
		s.cancelled()
	}
	return 0, s.ctx.Err()
}

func (s *blockingSource) Close() error { s.closed.Add(1); return nil }

type fakeServiceBackend struct {
	mu                                                                   sync.Mutex
	activeOwner, lastWriteOwner, lastReadOwner, launchOwner, shareOwner  uintptr
	clipboardText, launchURL, xdgURL, sharePath                          string
	clipboardWrites                                                      []string
	clipboardImageWrites                                                 [][]byte
	writeResult, hasLauncher, clipboardTouched, clipboardReadUnavailable bool
	fileLauncherUnavailable                                              bool
	readStarts, readCancelCount, launchStarts, launchCancelCnt, xdgCalls int
	imageReadStarts, imageReadCancelCount                                int
	shareStarts, shareCancelCount                                        int
	readDone                                                             func(clipboardReadInput)
	imageReadDone                                                        func(clipboardImageReadInput)
	shareDone                                                            func(fileShareInput)
	readStartErr, imageReadStartErr, launchStartErr, shareStartErr       error
	shareSyncOutcome                                                     *fileShareInput
	launchDone                                                           func(uriLaunchInput)
	xdgFn                                                                func(ctx context.Context, target string) nativeui.ServiceResult
	postFn                                                               func(fn func())
}

func newFakeServiceBackend() *fakeServiceBackend {
	return &fakeServiceBackend{activeOwner: 0x1001, writeResult: true, hasLauncher: true}
}

func (b *fakeServiceBackend) owner() uintptr { b.mu.Lock(); defer b.mu.Unlock(); return b.activeOwner }

func (b *fakeServiceBackend) hasBoundedClipboardRead() bool { return !b.clipboardReadUnavailable }

func (b *fakeServiceBackend) hasURILauncher() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.hasLauncher
}

func (b *fakeServiceBackend) hasFileLauncher() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return !b.fileLauncherUnavailable
}

func (b *fakeServiceBackend) writeClipboard(owner uintptr, text string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.clipboardTouched, b.lastWriteOwner = true, owner
	b.clipboardWrites = append(b.clipboardWrites, text)
	if !b.writeResult {
		return false
	}
	b.clipboardText = text
	return true
}

func (b *fakeServiceBackend) writeClipboardImage(owner uintptr, pngBytes []byte) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.clipboardTouched, b.lastWriteOwner = true, owner
	b.clipboardImageWrites = append(b.clipboardImageWrites, append([]byte(nil), pngBytes...))
	return b.writeResult
}

func (b *fakeServiceBackend) startClipboardRead(owner uintptr, done func(clipboardReadInput)) (func(), error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.readStarts++
	b.lastReadOwner = owner
	if b.readStartErr != nil {
		return nil, b.readStartErr
	}
	b.readDone = done
	cancelled := false
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if !cancelled {
			cancelled = true
			b.readCancelCount++
		}
	}, nil
}

func (b *fakeServiceBackend) startClipboardImageRead(owner uintptr, done func(clipboardImageReadInput)) (func(), error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.imageReadStarts++
	b.lastReadOwner = owner
	if b.imageReadStartErr != nil {
		return nil, b.imageReadStartErr
	}
	b.imageReadDone = done
	cancelled := false
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if !cancelled {
			cancelled = true
			b.imageReadCancelCount++
		}
	}, nil
}

func (b *fakeServiceBackend) startURILaunch(owner uintptr, uri string, done func(uriLaunchInput)) (func(), error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.launchStarts++
	b.launchOwner, b.launchURL = owner, uri
	if b.launchStartErr != nil {
		return nil, b.launchStartErr
	}
	b.launchDone = done
	cancelled := false
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if !cancelled {
			cancelled = true
			b.launchCancelCnt++
		}
	}, nil
}

func (b *fakeServiceBackend) startFileShare(owner uintptr, path string, done func(fileShareInput)) (func(), error) {
	b.mu.Lock()
	b.shareStarts++
	b.shareOwner, b.sharePath = owner, path
	err := b.shareStartErr
	syncOut := b.shareSyncOutcome
	if err == nil {
		b.shareDone = done
	}
	b.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if syncOut != nil {
		done(*syncOut)
	}
	cancelled := false
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if !cancelled {
			cancelled = true
			b.shareCancelCount++
		}
	}, nil
}

func (b *fakeServiceBackend) runXDGOpen(ctx context.Context, target string) nativeui.ServiceResult {
	b.mu.Lock()
	b.xdgCalls++
	b.xdgURL = target
	fn := b.xdgFn
	b.mu.Unlock()
	if fn != nil {
		return fn(ctx, target)
	}
	return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Link handed to the system."}
}

func (b *fakeServiceBackend) post(fn func()) {
	b.mu.Lock()
	custom := b.postFn
	b.mu.Unlock()
	if custom != nil {
		custom(fn)
		return
	}
	fn()
}

type linuxServiceSurface struct {
	recorder
	manager *serviceManager
}

func (s *linuxServiceSurface) DesktopServices() nativeframe.DesktopServices {
	return s.manager.desktopServices()
}

func newTestServiceMgr(t *testing.T) (*fakeServiceBackend, *serviceManager, nativeframe.DesktopServices) {
	t.Helper()
	b := newFakeServiceBackend()
	m := newServiceManager(b)
	t.Cleanup(m.shutdown)
	return b, m, m.desktopServices()
}

func TestGTKClipboardReadRequiresBoundedDisplay(t *testing.T) {
	backend := newFakeServiceBackend()
	backend.clipboardReadUnavailable = true
	services := newServiceManager(backend).desktopServices()
	mustErrIf(t, services.ReadClipboardAsync != nil || services.WriteClipboard == nil || services.OpenURLAsync == nil,
		"an unbounded clipboard display must keep writes and URL handoff only")
}

func TestGTKControllerHandshakeAdvertisesClipboardAndOpenURL(t *testing.T) {
	f := framefixture.NewServices(t)
	var hello *nativeui.Hello
	app := nativeframe.App{
		Name: "Editor", ID: "dev.gofastr.editor", Start: f.Start, Stop: f.Stop, Root: f.Root,
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			mustErr(t, json.Unmarshal([]byte(payload), &cmd))
			if cmd.Kind == "hello" {
				hello = cmd.Hello
			}
			return f.Command(payload)
		},
	}
	_, manager, _ := newTestServiceMgr(t)
	surf := &linuxServiceSurface{manager: manager}
	c := nativeframe.NewController(renderer, app, surf, inlineRun)
	c.Start(t.TempDir())
	t.Cleanup(func() {
		if err := c.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	if !c.Started() || len(surf.alerts) != 0 || hello == nil || hello.Renderer != RendererName {
		t.Fatalf("start failed: started=%v alerts=%v hello=%+v", c.Started(), surf.alerts, hello)
	}
	mustErrIf(t, hello.Capabilities[nativeui.CapabilityClipboard] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityClipboard], []string{
			sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardReadImage, sharing.ClipboardWriteImage,
		}) ||
		hello.Capabilities[nativeui.CapabilityOpenURL] != nativeui.SupportAvailable || !slices.Equal(hello.Operations[nativeui.CapabilityOpenURL], []string{links.OpenOperation}) ||
		hello.Capabilities[nativeui.CapabilitySharing] != nativeui.SupportAvailable || !slices.Equal(hello.Operations[nativeui.CapabilitySharing], []string{sharing.ShareFiles}),
		"unexpected hello capabilities/ops: %+v", hello)
	if _, err := nativeui.Negotiate(*hello); err != nil {
		t.Fatalf("nativeui.Negotiate rejected GTK hello: %v", err)
	}
}

func TestClipboardWriteValidationAndOwnership(t *testing.T) {
	backend, manager, services := newTestServiceMgr(t)
	backend.clipboardText = "existing clipboard"
	for name, bad := range map[string]string{
		"oversized": strings.Repeat("a", sharing.MaxTextBytes+1), "invalid UTF8": "hello\xffworld", "NUL byte": "hello\x00world",
	} {
		mustErrLogIf(t, services.WriteClipboard(bad), "%s: accepted invalid clipboard write", name)
	}
	mustErrIf(t, backend.clipboardTouched || backend.clipboardText != "existing clipboard",
		"invalid write touched clipboard: touched=%v text=%q", backend.clipboardTouched, backend.clipboardText)
	maxUTF8 := strings.Repeat("é", sharing.MaxTextBytes/2)
	if !services.WriteClipboard(maxUTF8) || backend.clipboardText != maxUTF8 {
		t.Fatalf("64 KiB clipboard write failed: len=%d", len(backend.clipboardText))
	}
	if !services.WriteClipboard("") || backend.clipboardText != "" {
		t.Fatalf("empty write did not clear clipboard: %q", backend.clipboardText)
	}
	backend.clipboardTouched, backend.activeOwner = false, 0
	if services.WriteClipboard("hello") || backend.clipboardTouched {
		t.Fatalf("missing owner wrote clipboard: touched=%v", backend.clipboardTouched)
	}
	backend.activeOwner = 0x1001
	manager.shutdown()
	if services.WriteClipboard("hello") || backend.clipboardTouched {
		t.Fatalf("closed manager wrote clipboard: touched=%v", backend.clipboardTouched)
	}
}

func TestClipboardReadOutcomesAndBounds(t *testing.T) {
	maxUTF8 := strings.Repeat("é", sharing.MaxTextBytes/2)
	for _, tc := range []struct {
		name        string
		owner       uintptr
		startErr    error
		input       clipboardReadInput
		wantStatus  nativeui.EffectStatus
		wantMessage string
		wantText    *string
	}{
		{"valid UTF-8 at 64 KiB", 0x1001, nil, clipboardReadInput{text: maxUTF8, hasText: true}, nativeui.EffectCompleted, "Read text from the clipboard.", &maxUTF8},
		{"empty text", 0x1001, nil, clipboardReadInput{text: "", hasText: true}, nativeui.EffectCompleted, "The clipboard text is empty.", ptrString("")},
		{"no text format", 0x1001, nil, clipboardReadInput{hasText: false}, nativeui.EffectFailed, "The clipboard contains no text.", nil},
		{"not supported error", 0x1001, nil, clipboardReadInput{err: errClipboardNoText}, nativeui.EffectFailed, "The clipboard contains no text.", nil},
		{"oversized flag from C scan", 0x1001, nil, clipboardReadInput{tooLong: true, hasText: true}, nativeui.EffectFailed, "Clipboard text exceeds 64 KiB.", nil},
		{"oversized Go string", 0x1001, nil, clipboardReadInput{text: strings.Repeat("a", sharing.MaxTextBytes+1), hasText: true}, nativeui.EffectFailed, "Clipboard text exceeds 64 KiB.", nil},
		{"invalid UTF-8", 0x1001, nil, clipboardReadInput{text: "bad\xffutf8", hasText: true}, nativeui.EffectFailed, "The clipboard contains invalid text.", nil},
		{"embedded NUL", 0x1001, nil, clipboardReadInput{text: "a\x00b", hasText: true}, nativeui.EffectFailed, "The clipboard contains invalid text.", nil},
		{"owner unavailable", 0, nil, clipboardReadInput{}, nativeui.EffectUnsupported, "The app window is unavailable for clipboard access.", nil},
		{"start error owner unavailable", 0x1001, errClipboardOwnerUnavailable, clipboardReadInput{}, nativeui.EffectUnsupported, "The app window is unavailable for clipboard access.", nil},
		{"read error", 0x1001, nil, clipboardReadInput{err: errClipboardReadFailed}, nativeui.EffectFailed, "Could not read text from the clipboard.", nil},
		{"cancelled error", 0x1001, nil, clipboardReadInput{cancelled: true}, nativeui.EffectCancelled, "Clipboard read was cancelled.", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend, _, services := newTestServiceMgr(t)
			backend.activeOwner, backend.readStartErr = tc.owner, tc.startErr
			var outcomes []nativeui.ServiceResult
			services.ReadClipboardAsync(t.Context(), func(res nativeui.ServiceResult) { outcomes = append(outcomes, res) })
			if backend.readDone != nil {
				backend.readDone(tc.input)
				backend.readDone(clipboardReadInput{text: "late", hasText: true})
			}
			if len(outcomes) != 1 || outcomes[0].Status != tc.wantStatus || outcomes[0].Message != tc.wantMessage {
				t.Fatalf("got %+v, want (%s, %q)", outcomes, tc.wantStatus, tc.wantMessage)
			}
			got := outcomes[0]
			if tc.wantText == nil && got.Clipboard != nil {
				t.Fatalf("expected nil clipboard payload, got %+v", got.Clipboard)
			}
			if tc.wantText != nil && (got.Clipboard == nil || got.Clipboard.Text != *tc.wantText) {
				t.Fatalf("clipboard payload = %+v, want %q", got.Clipboard, *tc.wantText)
			}
		})
	}
}

func TestClipboardReadCancelOnOwnerCloseAndShutdown(t *testing.T) {
	const sheetOwner uintptr = 0x2002
	backend := newFakeServiceBackend()
	backend.activeOwner = sheetOwner
	manager := newServiceManager(backend)
	services := manager.desktopServices()
	var outcomes []nativeui.ServiceResult
	services.ReadClipboardAsync(t.Context(), func(res nativeui.ServiceResult) { outcomes = append(outcomes, res) })
	mustErrIf(t, backend.readStarts != 1 || backend.readDone == nil, "clipboard read did not start")
	manager.cancelOwner(sheetOwner)
	mustErrIf(t, backend.readCancelCount != 1 || len(outcomes) != 1 || outcomes[0].Status != nativeui.EffectCancelled,
		"after cancelOwner: cancels=%d outcomes=%+v", backend.readCancelCount, outcomes)
	backend.readDone(clipboardReadInput{text: "late clipboard", hasText: true})
	mustErrIf(t, len(outcomes) != 1, "late callback settled after cancelOwner: %+v", outcomes)
	backend.activeOwner, backend.readDone = 0x1001, nil
	var postShutdown int
	services.ReadClipboardAsync(t.Context(), func(nativeui.ServiceResult) { postShutdown++ })
	manager.shutdown()
	mustErrIf(t, backend.readCancelCount != 2, "shutdown did not cancel in-flight read: cancels=%d", backend.readCancelCount)
	if backend.readDone != nil {
		backend.readDone(clipboardReadInput{text: "after shutdown", hasText: true})
	}
	mustErrIf(t, postShutdown != 0, "post-shutdown callback fired %d times", postShutdown)
}

func TestExternalURLValidationAndLauncherSelection(t *testing.T) {
	t.Run("rejects invalid URLs before launcher or xdg-open", func(t *testing.T) {
		backend, _, services := newTestServiceMgr(t)
		for _, bad := range []string{
			"", "file:///etc/passwd", "javascript:alert(1)", "mailto:user@example.com", "https://user:pass@example.org",
			"https://example.org/bad\nline", "https://example.org/bad\x00nul", "https://example.org/a\\b",
			"-flag-like", "https://example.org/" + strings.Repeat("x", 2029),
		} {
			var got nativeui.ServiceResult
			called := 0
			services.OpenURLAsync(t.Context(), bad, func(res nativeui.ServiceResult) { called++; got = res })
			mustErrLogIf(t, called != 1 || got.Status != nativeui.EffectFailed, "URL %q: called=%d result=%+v, want failed", bad, called, got)
		}
		mustErrIf(t, backend.launchStarts != 0 || backend.xdgCalls != 0, "invalid URLs reached platform launcher: gtk=%d xdg=%d", backend.launchStarts, backend.xdgCalls)
	})
	t.Run("prefers GtkUriLauncher for valid HTTP and HTTPS URLs", func(t *testing.T) {
		for _, target := range []string{"https://example.org/docs?q=1#top", "http://localhost:8080/health", "HTTPS://example.org/path"} {
			backend, _, services := newTestServiceMgr(t)
			var got nativeui.ServiceResult
			services.OpenURLAsync(t.Context(), target, func(res nativeui.ServiceResult) { got = res })
			mustErrIf(t, backend.launchStarts != 1 || backend.launchURL != target || backend.xdgCalls != 0,
				"%s: gtk=%d url=%q xdg=%d", target, backend.launchStarts, backend.launchURL, backend.xdgCalls)
			backend.launchDone(uriLaunchInput{ok: true})
			backend.launchDone(uriLaunchInput{err: errors.New("late")})
			mustErrIf(t, got.Status != nativeui.EffectCompleted, "%s: got %+v, want completed", target, got)
		}
	})
	t.Run("GtkUriLauncher dismissed, failed, and unsupported fallback", func(t *testing.T) {
		for _, tc := range []struct {
			url  string
			in   uriLaunchInput
			want nativeui.EffectStatus
		}{
			{"https://example.org/cancel", uriLaunchInput{cancelled: true}, nativeui.EffectCancelled},
			{"https://example.org/fail", uriLaunchInput{err: errors.New("boom")}, nativeui.EffectFailed},
		} {
			backend, _, services := newTestServiceMgr(t)
			var got nativeui.ServiceResult
			services.OpenURLAsync(t.Context(), tc.url, func(res nativeui.ServiceResult) { got = res })
			backend.launchDone(tc.in)
			if got.Status != tc.want || backend.xdgCalls != 0 {
				t.Fatalf("%s: got=%+v xdg=%d", tc.url, got, backend.xdgCalls)
			}
		}
		backend, _, services := newTestServiceMgr(t)
		done := make(chan nativeui.ServiceResult, 1)
		services.OpenURLAsync(t.Context(), "https://example.org/fallback", func(res nativeui.ServiceResult) { done <- res })
		backend.launchDone(uriLaunchInput{unsupported: true})
		select {
		case got := <-done:
			if got.Status != nativeui.EffectCompleted || backend.xdgCalls != 1 || backend.xdgURL != "https://example.org/fallback" {
				t.Fatalf("fallback: got=%+v xdgCalls=%d url=%q", got, backend.xdgCalls, backend.xdgURL)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for xdg-open fallback")
		}
	})
	t.Run("falls back to xdg-open when GtkUriLauncher symbols are absent", func(t *testing.T) {
		backend, _, services := newTestServiceMgr(t)
		backend.hasLauncher = false
		backend.xdgFn = func(context.Context, string) nativeui.ServiceResult {
			return nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "No desktop URL launcher is available."}
		}
		done := make(chan nativeui.ServiceResult, 1)
		services.OpenURLAsync(t.Context(), "https://example.org/help", func(res nativeui.ServiceResult) { done <- res })
		select {
		case got := <-done:
			if got.Status != nativeui.EffectUnsupported || backend.launchStarts != 0 || backend.xdgCalls != 1 {
				t.Fatalf("got=%+v gtk=%d xdg=%d", got, backend.launchStarts, backend.xdgCalls)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for xdg-open result")
		}
	})
	t.Run("cancels in-flight URL launch on owner close", func(t *testing.T) {
		const sheetOwner uintptr = 0x3003
		backend, manager, services := newTestServiceMgr(t)
		backend.activeOwner = sheetOwner
		var outcomes []nativeui.ServiceResult
		services.OpenURLAsync(t.Context(), "https://example.org/slow", func(res nativeui.ServiceResult) { outcomes = append(outcomes, res) })
		manager.cancelOwner(sheetOwner)
		mustErrIf(t, backend.launchCancelCnt != 1 || len(outcomes) != 1 || outcomes[0].Status != nativeui.EffectCancelled,
			"cancelOwner: cancels=%d outcomes=%+v", backend.launchCancelCnt, outcomes)
		backend.launchDone(uriLaunchInput{ok: true})
		mustErrIf(t, len(outcomes) != 1, "late URI callback settled after cancelOwner: %+v", outcomes)
	})
	t.Run("unavailable when owner window is absent", func(t *testing.T) {
		backend, _, services := newTestServiceMgr(t)
		backend.activeOwner = 0
		var got nativeui.ServiceResult
		services.OpenURLAsync(t.Context(), "https://example.org/help", func(res nativeui.ServiceResult) { got = res })
		if got.Status != nativeui.EffectUnsupported || backend.launchStarts != 0 || backend.xdgCalls != 0 {
			t.Fatalf("missing owner: got=%+v gtk=%d xdg=%d", got, backend.launchStarts, backend.xdgCalls)
		}
	})
}

func TestXDGOpenArgsAndRunner(t *testing.T) {
	if args, err := xdgOpenArgs("https://example.org/path?a=1&b=2"); err != nil || !slices.Equal(args, []string{"https://example.org/path?a=1&b=2"}) {
		t.Fatalf("valid URL: args=%q err=%v", args, err)
	}
	for _, bad := range []string{"", "--help", "file:///tmp/a", "javascript:alert(1)", "https://example.org/a\nb"} {
		if _, err := xdgOpenArgs(bad); err == nil {
			t.Errorf("xdgOpenArgs(%q) succeeded, want error", bad)
		}
	}
	lookFound := func(name string) (string, error) {
		mustErrIf(t, name != "xdg-open", "unexpected binary lookup %q", name)
		return "/usr/bin/xdg-open", nil
	}
	lookMissing := func(string) (string, error) { return "", exec.ErrNotFound }
	var gotName string
	var gotArgs []string
	res := runXDGOpenCommand(context.Background(), lookFound, func(ctx context.Context, name string, args ...string) error {
		if _, ok := ctx.Deadline(); !ok {
			t.Error("xdg-open runner did not receive a bounded timeout")
		}
		gotName, gotArgs = name, slices.Clone(args)
		return nil
	}, "https://example.org/open", time.Second)
	mustErrIf(t, res.Status != nativeui.EffectCompleted || gotName != "/usr/bin/xdg-open" || !slices.Equal(gotArgs, []string{"https://example.org/open"}),
		"completed: res=%+v name=%q args=%q", res, gotName, gotArgs)
	if res = runXDGOpenCommand(context.Background(), lookMissing, func(context.Context, string, ...string) error { t.Fatal("runner called"); return nil }, "https://example.org/open", time.Second); res.Status != nativeui.EffectUnsupported {
		t.Fatalf("missing xdg-open: %+v", res)
	}
	if res = runXDGOpenCommand(context.Background(), lookFound, func(context.Context, string, ...string) error { return errors.New("exit status 4") }, "https://example.org/open", time.Second); res.Status != nativeui.EffectFailed {
		t.Fatalf("non-zero exit: %+v", res)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if res = runXDGOpenCommand(ctx, lookFound, func(runCtx context.Context, _ string, _ ...string) error {
		cancel()
		<-runCtx.Done()
		return runCtx.Err()
	}, "https://example.org/open", time.Second); res.Status != nativeui.EffectCancelled {
		t.Fatalf("cancelled: %+v", res)
	}
	if res = runXDGOpenCommand(context.Background(), lookFound, func(runCtx context.Context, _ string, _ ...string) error { <-runCtx.Done(); return runCtx.Err() }, "https://example.org/open", 15*time.Millisecond); res.Status != nativeui.EffectFailed {
		t.Fatalf("timed out: %+v", res)
	}
}

func TestInstalledXDGOpenAcceptsValidatedURL(t *testing.T) {
	installed, err := exec.LookPath("xdg-open")
	if err != nil {
		t.Skip("xdg-open unavailable")
	}
	const target = "https://example.org/path?one=1&two=2"
	dir := t.TempDir()
	mustErr(t, os.WriteFile(filepath.Join(dir, "browser"), []byte("#!/bin/sh\n[ \"$#\" -eq 1 ] || exit 1\nprintf '%s\\n' \"$1\"\n"), 0700))
	var output []byte
	result := runXDGOpenCommand(t.Context(), func(string) (string, error) { return installed, nil },
		func(ctx context.Context, name string, args ...string) error {
			cmd := exec.CommandContext(ctx, name, args...)
			cmd.Env = []string{
				"HOME=" + dir, "DE=generic", "BROWSER=browser", "PATH=" + dir + ":/usr/bin:/bin",
				"XDG_DATA_HOME=" + dir, "XDG_DATA_DIRS=" + dir, "XDG_CONFIG_HOME=" + dir, "XDG_CONFIG_DIRS=" + dir,
			}
			var err error
			output, err = cmd.CombinedOutput()
			return err
		}, target, 3*time.Second)
	mustErrIf(t, result.Status != nativeui.EffectCompleted || string(output) != target+"\n",
		"installed xdg-open did not pass the URL to the browser: %s, output %q", result.Status, output)
}

func gtkServiceApp(t *testing.T, calls *[]framefixture.ServiceCall) App {
	t.Helper()
	settle := func(_ context.Context, req nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
		*calls = append(*calls, framefixture.ServiceCall{Request: req, Outcome: outcome})
		return nativeui.Result{}, nil
	}
	editorScreen := func(title, draftKey string, withSheet bool) nativeui.Screen {
		actions := []nativeui.Action{{ID: "copy", Label: "Copy", Primary: true}, {ID: "read", Label: "Read", Icon: nativeui.IconNotes}, {ID: "open", Label: "Open", Icon: nativeui.IconInfo}}
		if withSheet {
			actions = append(actions, nativeui.Action{ID: "sheet", Label: "Sheet"})
		}
		return nativeui.Screen{
			Title: title, Actions: actions,
			Form: &nativeui.Form{
				Fields: []nativeui.Field{{Key: "body", Kind: "multiline", Label: "Text", Value: "initial"}, {Key: "url", Kind: "text", Label: "URL", Value: "https://example.org/docs", Required: true}},
				Draft:  &nativeui.Draft{Key: draftKey},
			},
		}
	}
	svcActions := map[string]nativeui.Handle{
		"copy": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "copy", Clipboard: &sharing.Clipboard{Text: req.Values["body"]}}}, nil
		},
		"read": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "read", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardRead}}}, nil
		},
		"open": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "open", OpenURL: &links.Open{URL: req.Values["url"]}}}, nil
		},
	}
	rootActions := map[string]nativeui.Handle{
		"copy": svcActions["copy"], "read": svcActions["read"], "open": svcActions["open"],
		"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/sheet"}}, nil
		},
	}
	services := map[string]nativeui.ServiceRespond{"copy": settle, "read": settle, "open": settle}
	built, err := nativeui.New("/",
		nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return editorScreen("Main", "main", true), nil
		}, Actions: rootActions, Services: services},
		nativeui.Route{Path: "/sheet", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return editorScreen("Sheet", "sheet", false), nil
		}, Actions: svcActions, Services: services},
	)
	mustErr(t, err)
	var rt *nativeui.Runtime
	return App{
		Name: "GTK Services", ID: "dev.gofastr.gtkservices",
		Start: func(dir string) error {
			drafts, err := behavior.NewFileDraftStore(filepath.Join(dir, "drafts"))
			if err != nil {
				return err
			}
			rt, err = nativeui.NewRuntime(built, nativeui.RuntimeOptions{Drafts: drafts})
			return err
		},
		Stop: func() error { return nil }, Root: built.Root,
		Command: func(payload string) (string, error) { return rt.CommandJSON(context.Background(), payload) },
	}
}

func startGTKServiceEditors(t *testing.T, run func(func() func()), calls *[]framefixture.ServiceCall) (*nativeframe.Controller, *linuxServiceSurface, *fakeServiceBackend) {
	t.Helper()
	backend, manager, _ := newTestServiceMgr(t)
	surf := &linuxServiceSurface{manager: manager}
	c := nativeframe.NewController(renderer, gtkServiceApp(t, calls), surf, run)
	c.Start(t.TempDir())
	t.Cleanup(func() {
		if err := c.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	return c, surf, backend
}

func TestGTKMainWindowAndSheetServicesPreserveDrafts(t *testing.T) {
	const mainWin, sheetWin uintptr = 0x1001, 0x2002
	var calls []framefixture.ServiceCall
	c, surf, backend := startGTKServiceEditors(t, inlineRun, &calls)
	initialMain, _ := c.State(0)
	c.Edit(0, "body", "main draft text")
	c.Action(0, "copy")
	mustErrIf(t, backend.lastWriteOwner != mainWin || backend.clipboardText != "main draft text" || len(calls) != 1 || calls[0].Outcome.Status != nativeui.EffectCompleted,
		"main copy: owner=%x text=%q calls=%+v", backend.lastWriteOwner, backend.clipboardText, calls)
	c.Action(0, "read")
	if !c.Busy() || backend.lastReadOwner != mainWin {
		t.Fatalf("main read did not start on main window: busy=%v owner=%x", c.Busy(), backend.lastReadOwner)
	}
	backend.readDone(clipboardReadInput{text: "pasted from linux", hasText: true})
	if c.Busy() || len(calls) != 2 || calls[1].Outcome.Clipboard == nil || calls[1].Outcome.Clipboard.Text != "pasted from linux" {
		t.Fatalf("main read settlement: busy=%v calls=%+v", c.Busy(), calls)
	}
	c.Action(0, "open")
	backend.launchDone(uriLaunchInput{cancelled: true})
	if c.Busy() || len(calls) != 3 || calls[2].Outcome.Status != nativeui.EffectCancelled {
		t.Fatalf("main open cancelled: busy=%v calls=%+v", c.Busy(), calls)
	}
	if afterMain, _ := c.State(0); afterMain.Instance != initialMain.Instance || !afterMain.Dirty || afterMain.Values["body"] != "main draft text" {
		t.Fatalf("main draft lost across services: %+v", afterMain)
	}
	c.Action(0, "sheet")
	v := mapFrame(c.Frame(false))
	mustErrIf(t, v.Sheet == nil, "sheet did not open")
	backend.activeOwner = sheetWin
	sheetLevel := v.Sheet.Content.Level
	initialSheet, _ := c.State(sheetLevel)
	c.Edit(sheetLevel, "body", "sheet draft text")
	c.Action(sheetLevel, "copy")
	mustErrIf(t, backend.lastWriteOwner != sheetWin || backend.clipboardText != "sheet draft text" || len(calls) != 4,
		"sheet copy: owner=%x text=%q calls=%d", backend.lastWriteOwner, backend.clipboardText, len(calls))
	c.Action(sheetLevel, "open")
	if !c.Busy() || backend.launchOwner != sheetWin || backend.launchURL != "https://example.org/docs" {
		t.Fatalf("sheet open: busy=%v owner=%x url=%q", c.Busy(), backend.launchOwner, backend.launchURL)
	}
	backend.launchDone(uriLaunchInput{ok: true})
	if c.Busy() || len(calls) != 5 || calls[4].Outcome.Status != nativeui.EffectCompleted {
		t.Fatalf("sheet open settlement: busy=%v calls=%+v", c.Busy(), calls)
	}
	c.Action(sheetLevel, "read")
	if !c.Busy() || backend.lastReadOwner != sheetWin {
		t.Fatalf("sheet read did not start on sheet window: busy=%v owner=%x", c.Busy(), backend.lastReadOwner)
	}
	c.CloseSheet()
	if c.Busy() || len(calls) != 6 || calls[5].Outcome.Status != nativeui.EffectCancelled {
		t.Fatalf("sheet read cancel: busy=%v calls=%+v", c.Busy(), calls)
	}
	backend.readDone(clipboardReadInput{text: "late", hasText: true})
	mustErrIf(t, len(calls) != 6, "late sheet read callback settled twice: %d", len(calls))
	if afterSheet, _ := c.State(sheetLevel); afterSheet.Instance != initialSheet.Instance || !afterSheet.Dirty || afterSheet.Values["body"] != "sheet draft text" || surf.asked != 1 || backend.readCancelCount != 1 {
		t.Fatalf("sheet draft/cancel state bad: %+v asked=%d cancels=%d", afterSheet, surf.asked, backend.readCancelCount)
	}
	c.Action(sheetLevel, "open")
	c.Edit(sheetLevel, "url", "")
	c.CloseSheet()
	if kept, _ := c.State(sheetLevel); c.Busy() || c.Frame(false).Sheet == nil || !kept.Dirty || kept.Values["url"] != "" || kept.Values["body"] != "sheet draft text" ||
		backend.launchCancelCnt != 1 || len(calls) != 7 || calls[6].Outcome.Status != nativeui.EffectCancelled || calls[6].Request.Values["url"] != "https://example.org/docs" || surf.asked != 2 {
		t.Fatalf("sheet close did not settle its URL and preserve invalid draft: state=%+v calls=%d cancels=%d prompts=%d", kept, len(calls), backend.launchCancelCnt, surf.asked)
	}
	surf.keep = "discard"
	c.CloseSheet()
	mustErrIf(t, c.Frame(false).Sheet != nil, "second sheet close did not discard its draft and finish")
	backend.launchDone(uriLaunchInput{ok: true})
	mustErrIf(t, len(calls) != 7, "late sheet URL result settled twice")
	backend.activeOwner, surf.keep = mainWin, ""
	c.Action(0, "open")
	c.Edit(0, "url", "")
	closed := false
	c.Close(func() { closed = true })
	if kept, _ := c.State(0); c.Busy() || closed || !kept.Dirty || kept.Values["url"] != "" || kept.Values["body"] != "main draft text" ||
		surf.asked != 4 || backend.launchCancelCnt != 2 || len(calls) != 8 || calls[7].Outcome.Status != nativeui.EffectCancelled || calls[7].Request.Values["url"] != "https://example.org/docs" {
		t.Fatalf("window close did not settle its URL and preserve invalid draft: busy=%v closed=%v state=%+v calls=%d cancels=%d prompts=%d", c.Busy(), closed, kept, len(calls), backend.launchCancelCnt, surf.asked)
	}
	backend.launchDone(uriLaunchInput{ok: true})
	surf.keep = "discard"
	c.Close(func() { closed = true })
	if !closed || surf.asked != 5 || backend.launchCancelCnt != 2 || len(calls) != 8 {
		t.Fatalf("second window close did not discard its draft and finish: closed=%v calls=%d cancels=%d prompts=%d", closed, len(calls), backend.launchCancelCnt, surf.asked)
	}
}

func TestGTKCloseAfterURLResultWithInvalidDraft(t *testing.T) {
	outcomes := []struct {
		name      string
		result    uriLaunchInput
		status    nativeui.EffectStatus
		holdReply bool
	}{
		{"success", uriLaunchInput{ok: true}, nativeui.EffectCompleted, false},
		{"failure", uriLaunchInput{err: errors.New("launch failed")}, nativeui.EffectFailed, false},
		{"cancelled", uriLaunchInput{cancelled: true}, nativeui.EffectCancelled, false},
		{"success-with-reply-in-flight", uriLaunchInput{ok: true}, nativeui.EffectCompleted, true},
	}
	for _, owner := range []string{"window", "sheet"} {
		for _, outcome := range outcomes {
			t.Run(owner+"/"+outcome.name, func(t *testing.T) {
				var calls []framefixture.ServiceCall
				var holdNext bool
				var heldReply func()
				c, surf, backend := startGTKServiceEditors(t, func(work func() func()) {
					reply := work()
					if holdNext {
						holdNext, heldReply = false, reply
						return
					}
					reply()
				}, &calls)
				level, closed := 0, false
				closeEditor := func() { c.Close(func() { closed = true }) }
				if owner == "sheet" {
					c.Action(0, "sheet")
					sheet := c.Frame(false).Sheet
					mustErrIf(t, sheet == nil, "sheet did not open")
					level, backend.activeOwner = sheet.Pane.Level, 0x2002
					closeEditor = func() { c.CloseSheet(); closed = c.Frame(false).Sheet == nil }
				}
				const target = "https://example.org/docs"
				c.Action(level, "open")
				if !c.Busy() || backend.launchOwner != backend.activeOwner || backend.launchURL != target {
					t.Fatalf("URL handoff did not start: busy=%v owner=%x url=%q", c.Busy(), backend.launchOwner, backend.launchURL)
				}
				c.Edit(level, "url", "")
				holdNext = outcome.holdReply
				backend.launchDone(outcome.result)
				if outcome.status != nativeui.EffectCancelled && (!c.Busy() || len(calls) != 0) {
					t.Fatalf("invalid edit settled before close: busy=%v calls=%d", c.Busy(), len(calls))
				}
				closeEditor()
				if outcome.holdReply {
					mustErrIf(t, heldReply == nil, "service result reply was not held")
					heldReply()
				}
				if kept, ok := c.State(level); c.Busy() || closed || surf.asked != 1 || !ok || !kept.Dirty || kept.Values["url"] != "" {
					t.Fatalf("close did not reach leave prompt: busy=%v closed=%v prompts=%d state=%+v calls=%d", c.Busy(), closed, surf.asked, kept, len(calls))
				}
				if len(calls) != 1 || calls[0].Outcome.Status != outcome.status || calls[0].Request.Values["url"] != target || backend.launchCancelCnt != 0 {
					t.Fatalf("close did not settle observed result once: calls=%+v cancellations=%d", calls, backend.launchCancelCnt)
				}
				backend.launchDone(uriLaunchInput{ok: true})
				surf.keep = "discard"
				closeEditor()
				if c.Busy() || !closed || surf.asked != 2 || len(calls) != 1 || backend.launchStarts != 1 {
					t.Fatalf("discard did not finish close: busy=%v closed=%v prompts=%d calls=%d launches=%d", c.Busy(), closed, surf.asked, len(calls), backend.launchStarts)
				}
			})
		}
	}
}

func ptrString(s string) *string { return &s }

func TestDropPath(t *testing.T) {
	for _, list := range []string{"file:///docs/a%20b.txt", "# File\r\nfile://localhost/docs/a%20b.txt\r\n", "file://LOCALHOST/docs/a%20b.txt"} {
		if got := dropPath(list); got != "/docs/a b.txt" {
			t.Errorf("decoded %q as %q", list, got)
		}
	}
	for _, list := range []string{"", "# empty", "file:///a\r\nfile:///b", "file:///a\nhttps://example.org",
		"file:///a\x00file:///b", "https://example.org/a", "smb://host/a", "file://remote/a", "file://user@localhost/a",
		"file://localho%C5%BFt/docs/a.txt", "file://localho\u017ft/docs/a.txt",
		"file:///a?b", "file:///a#b", "file:relative", "file:////host/share", "file:///../b", "file:///a/%2E%2e/b",
		"file:///a%2fb", "file:///a%00b", "file:///a%0ab", "file:///%ff", "file:///a%", "file:///", "file:///" + strings.Repeat("x", maxDropURIBytes)} {
		if got := dropPath(list); got != "" {
			t.Errorf("accepted %q as %q", list, got)
		}
	}
}

type dropFixture struct {
	App
	commands        []nativeui.Command
	outcomes        []nativeui.EffectStatus
	contents, draft string
	info            files.StreamInfo
	holdComplete    bool
	held            string
	lastReply       nativeui.Reply
}

func newDropFixture(t *testing.T) *dropFixture {
	t.Helper()
	f := &dropFixture{}
	route := func(path, action string) nativeui.Route {
		return nativeui.Route{Path: path, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Drop", FileDropAction: action,
				Form: &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Label: "Body", Kind: "text"}}},
				Actions: []nativeui.Action{{ID: "import", Label: "Open"}, {ID: "sheet", Label: "Sheet"}, {ID: "next", Label: "Next"},
					{ID: "save", Label: "Save", Commit: true}}}, nil
		}, Actions: map[string]nativeui.Handle{
			"save": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{}, errors.New("save failed")
			},
			"import": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "import",
					StreamPick: &files.StreamPick{Title: "Open", Extensions: []string{".txt"}, MaxBytes: 8}}}, nil
			},
			"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/sheet"}}, nil
			},
			"next": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "push", Route: "/other"}}, nil
			},
		}, Files: map[string]nativeui.FileRespond{"import": func(_ context.Context, req nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
			if result.Handle == nil {
				return nativeui.Result{}, nil
			}
			defer result.Handle.Close()
			r, err := result.Handle.Open()
			if err != nil {
				return nativeui.Result{}, err
			}
			defer r.Close()
			data, err := io.ReadAll(r)
			f.contents, f.draft, f.info = string(data), req.Values["body"], result.Handle.Info()
			return nativeui.Result{}, err
		}}}
	}
	app, err := nativeui.New("/", route("/", "import"), route("/sheet", "import"), route("/other", ""))
	mustErr(t, err)
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	mustErr(t, err)
	f.App = App{Name: "Drop", ID: "dev.gofastr.drop", Start: func(string) error { return nil }, Stop: func() error { return nil }, Root: app.Root,
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
				return "", err
			}
			f.commands = append(f.commands, cmd)
			if cmd.Kind == "complete" && f.holdComplete {
				f.holdComplete, f.held = false, payload
				return "", errors.New("completion not delivered")
			}
			if cmd.Kind == "file-result" {
				f.outcomes = append(f.outcomes, cmd.FileResult.Status)
			}
			reply, err := rt.CommandJSON(t.Context(), payload)
			f.lastReply = nativeui.Reply{}
			if err == nil {
				err = json.Unmarshal([]byte(reply), &f.lastReply)
			}
			mustErrLogIf(t, strings.Contains(payload+reply, "private-drop-"), "drop path appeared on the wire")
			return reply, err
		}}
	return f
}

func dropInput(t *testing.T, suffix, data string) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "private-drop-input"+suffix)
	mustErr(t, os.WriteFile(name, []byte(data), 0600))
	return name
}

func TestFileDropAdmissionAndStream(t *testing.T) {
	f := newDropFixture(t)
	owner := fileOwner{id: 1}
	m := newFileManager(fileHost{dir: t.TempDir(), activeOwner: func() (fileOwner, bool) { return owner, true }, run: func(fn func()) { fn() }})
	defer m.closeAll()
	c := nativeframe.NewController(rendererFor(true), f.App, newFileSurface(&surface{}, m), func(work func() func()) { work()() })
	c.Start(m.host.dir)
	defer c.Shutdown()
	target := func() nativeframe.FileDropTarget {
		t.Helper()
		p := dropTarget(c.Frame(false), owner.sheet)
		mustErrIf(t, p == nil, "missing target")
		return *p
	}
	drop := fileDrop{owner: owner, path: dropInput(t, ".txt", "12345678")}
	stale := target()
	c.Edit(0, "body", "unsaved")
	before := len(f.commands)
	mustErrIf(t, m.dropFile(c, stale, drop) || len(f.commands) != before, "stale draft revision started an action")
	if !m.dropFile(c, target(), drop) || f.contents != "12345678" || f.info.Size != 8 || f.info.Name != filepath.Base(drop.path) ||
		!strings.HasPrefix(f.info.MediaType, "text/plain") || f.draft != "unsaved" {
		t.Fatalf("drop contents=%q info=%+v draft=%q outcomes=%v", f.contents, f.info, f.draft, f.outcomes)
	}
	if state, ok := c.State(0); !ok || !state.Dirty || state.Values["body"] != "unsaved" {
		t.Fatal("import discarded the dirty draft")
	}
	cmd := f.commands[before:]
	mustErrIf(t, len(cmd) < 4 || cmd[0].Kind != "action" || !cmd[0].FileDrop || cmd[0].Action != "import" || cmd[0].Revision == 0 ||
		cmd[1].Kind != "complete" || cmd[1].RequestID != cmd[0].RequestID ||
		cmd[2].Kind != "file-result" || cmd[2].FileID == "" || cmd[2].FileResult.File != nil || cmd[2].FileResult.Status != nativeui.EffectCompleted ||
		cmd[3].Kind != "complete" || cmd[3].RequestID != cmd[2].RequestID,
		"unexpected drop protocol: %+v", cmd)
	for _, name := range []string{dropInput(t, ".txt", "123456789"), dropInput(t, ".bin", "wrong"), t.TempDir(), filepath.Join(t.TempDir(), "missing.txt")} {
		n := len(f.outcomes)
		if !m.dropFile(c, target(), fileDrop{owner: owner, path: name}) || len(f.outcomes) != n+1 || f.outcomes[n] != nativeui.EffectFailed || c.Busy() || m.active != nil {
			t.Fatalf("invalid input failed to settle: %v", f.outcomes)
		}
	}
	// Pause before the worker opens its input, then lose the owner.
	var copyFile func()
	m.host.run = func(run func()) { copyFile = run }
	active := target()
	mustErrIf(t, !m.dropFile(c, active, drop) || copyFile == nil, "drop did not schedule the file worker")
	mustErrLogIf(t, !c.Busy() || m.dropFile(c, active, drop), "second drop admitted while copying")
	m.ownerLost(owner)
	copyFile()
	if c.Busy() || m.active != nil || f.outcomes[len(f.outcomes)-1] != nativeui.EffectCancelled {
		t.Fatalf("owner loss did not cancel the import: %v", f.outcomes)
	}
	m.host.run = func(run func()) { run() }
	c.Edit(0, "body", "")
	main := target()
	c.Action(0, "sheet")
	if c.Frame(false).Sheet == nil {
		t.Fatalf("sheet action failed: %+v", c.Frame(false))
	}
	owner = fileOwner{sheet: true, id: 2}
	mustErrIf(t, m.dropFile(c, main, drop), "covered pane accepted a drop")
	drop.owner = owner
	mustErrIf(t, !m.dropFile(c, target(), drop) || f.outcomes[len(f.outcomes)-1] != nativeui.EffectCompleted, "sheet drop failed")
	sheet := target()
	c.Action(1, "next")
	mustErrIf(t, dropTarget(c.Frame(false), true) != nil || m.dropFile(c, sheet, drop), "undeclared screen accepted a drop")
}

const previewText = "<b>Literal & selectable</b>\nhttps://example.org"

func mediaPhoto(t *testing.T) nativeui.Image {
	t.Helper()
	src := image.NewRGBA(image.Rect(0, 0, 800, 400))
	draw.Draw(src, src.Bounds(), image.NewUniform(color.RGBA{R: 240, A: 255}), image.Point{}, draw.Src)
	var buf bytes.Buffer
	mustErr(t, jpeg.Encode(&buf, src, nil))
	return nativeui.Image{ID: "sun", Alt: "Red sky", Width: 800, Height: 400, Data: buf.Bytes(), Destination: "/photo"}
}

func TestMediaPixels(t *testing.T) {
	photo := mediaPhoto(t)
	for _, tt := range []struct {
		detail bool
		size   image.Point
	}{{false, image.Pt(128, 64)}, {true, image.Pt(640, 320)}} {
		pixels := mediaPixels(photo, tt.detail)
		if pixels == nil || pixels.Bounds().Size() != tt.size || pixels.Pix[0] < 230 || pixels.Pix[2] > 10 || pixels.Pix[3] != 255 {
			t.Fatalf("expected red RGBA pixels at %v", tt.size)
		}
	}
	for _, change := range []func(*nativeui.Image){
		func(i *nativeui.Image) { i.Width++ },
		func(i *nativeui.Image) { i.Data = i.Data[:len(i.Data)-100] },
		func(i *nativeui.Image) { i.Data = make([]byte, 129<<10) },
		func(i *nativeui.Image) { i.Data = []byte("https://example.org/photo.jpg") },
	} {
		bad := photo
		change(&bad)
		mustErrIf(t, mediaPixels(bad, true) != nil, "decoded invalid preview")
	}
}

func mediaTestApp(t *testing.T) (App, *behavior.FileDraftStore) {
	t.Helper()
	photo := mediaPhoto(t)
	agenda := nativeui.Attachment{ID: "agenda", Name: "Work & home.md", MediaType: "text/markdown", Size: len(previewText), Destination: "/agenda"}
	removed := false
	ui, err := nativeui.NewWithExtensions("/", []extension.Definition{media.Definition()},
		nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			s := nativeui.Screen{Title: "Editor", Requires: []nativeui.Requirement{{Capability: nativeui.Capability(media.Name)}},
				Form: &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Label: "Body", Kind: "text", Value: "Saved"}},
					Draft: &nativeui.Draft{Key: "editor"}}}
			if removed {
				return s, nil
			}
			block, err := media.Block("files", media.Content{Attachments: []nativeui.Attachment{agenda}})
			s.Images = []nativeui.Image{photo}
			s.Components = []extension.Component{block}
			return s, err
		}},
		nativeui.Route{Path: "/agenda", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			block, err := media.Block("detail", media.Content{Images: []nativeui.Image{photo},
				Preview: &nativeui.FilePreview{File: agenda, Caption: "Agenda", PreviewTitle: "Markdown source", Text: previewText}})
			return nativeui.Screen{Title: "Agenda", Components: []extension.Component{block},
				Actions: []nativeui.Action{{ID: "remove", Label: "Remove"}}}, err
		}, Actions: map[string]nativeui.Handle{"remove": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			removed = true
			return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "pop"}}, nil
		}}},
		nativeui.Route{Path: "/photo", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			file := nativeui.Attachment{ID: photo.ID, Name: "sky.jpg", MediaType: "image/jpeg", Size: len(photo.Data), Destination: "/photo"}
			return nativeui.Screen{Title: "Photo", FilePreview: &nativeui.FilePreview{File: file}, Images: []nativeui.Image{photo}}, nil
		}})
	mustErr(t, err)
	drafts, err := behavior.NewFileDraftStore(t.TempDir())
	mustErr(t, err)
	rt, err := nativeui.NewRuntime(ui, nativeui.RuntimeOptions{Drafts: drafts})
	mustErr(t, err)
	return App{Name: "Attachments", Root: ui.Root, Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(payload string) (string, error) { return rt.CommandJSON(t.Context(), payload) }}, drafts
}

func TestGTKMediaNegotiationAndDraft(t *testing.T) {
	app, drafts := mediaTestApp(t)
	command := app.Command
	app.Command = func(payload string) (string, error) {
		var cmd nativeui.Command
		mustErr(t, json.Unmarshal([]byte(payload), &cmd))
		if h := cmd.Hello; h != nil {
			mustErrIf(t, !slices.Equal(h.Components, []string{media.Name}) || h.Capabilities[nativeui.CapabilityPDFPreview] == nativeui.SupportAvailable ||
				h.Capabilities[nativeui.CapabilityFiles] == nativeui.SupportAvailable,
				"unexpected GTK advertisement without a chooser: %+v", h)
		}
		return command(payload)
	}
	s := &surface{}
	c := nativeframe.NewController(rendererFor(false), app, s, func(work func() func()) { work()() })
	c.Start(t.TempDir())
	defer c.Shutdown()
	main := mapFrame(c.Frame(false)).Content
	if !c.Started() || len(main.Media) != 2 || len(main.Media[0].Images) != 1 || len(main.Media[1].Files) != 1 {
		t.Fatalf("missing screen or component media: %v", s.alerts)
	}
	file := main.Media[1].Files[0]
	mustErrIf(t, !file.Linked || file.Key != "component/files/file/agenda" || file.Name != "Work & home.md" || file.Icon != nativeui.IconFile, "attachment: %+v", file)
	c.Edit(0, "body", "Unsaved")
	c.OpenMedia(0, main.Key, "/agenda")
	mustErrIf(t, c.Depth() != 1, "accepted a raw route as a media key")
	c.OpenMedia(0, main.Key, file.Key)
	v := mapFrame(c.Frame(false))
	mustErrIf(t, !v.Content.Busy || v.Sheet == nil || len(v.Sheet.Content.Media) != 1, "expected an attachment sheet over the editor")
	preview := v.Sheet.Content.Media[0].Preview
	mustErrIf(t, preview == nil || preview.File.Linked || preview.Text != previewText || preview.Title != "Markdown source", "preview: %+v", preview)
	if draft, ok, err := drafts.Load(t.Context(), "editor"); err != nil || !ok || draft.Current["body"] != "Unsaved" {
		t.Fatalf("missing checkpoint before attachment opened: %v", err)
	}
	c.Action(1, "remove")
	after := mapFrame(c.Frame(false))
	mustErrIf(t, after.Sheet != nil || len(after.Content.Media) != 0 || !sameShape(main, after.Content) || after.Content.Form.Fields[0].Value != "Unsaved",
		"media refresh failed to preserve the editor")
	c.OpenMedia(0, main.Key, file.Key)
	if c.Depth() != 1 || len(s.alerts) > 0 {
		t.Fatalf("removed attachment remained active: %v", s.alerts)
	}
}

func testGTKClipboardPNG(t *testing.T) *sharing.ClipboardImage {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.SetRGBA(0, 0, color.RGBA{R: 12, G: 34, B: 56, A: 255})
	mustErr(t, png.Encode(&buf, img))
	out := &sharing.ClipboardImage{MediaType: sharing.ClipboardPNGMediaType, Data: buf.Bytes()}
	mustErr(t, out.Validate())
	return out
}

func TestGTKMultiAndFolderImport(t *testing.T) {
	full := rendererForCapabilities(true, true, true)
	mustErrIf(t, !full.MultiFilePick || !full.FolderPick || !full.FileDrop || full.Capabilities[nativeui.CapabilityFiles] != nativeui.SupportAvailable, "full = %+v", full)
	noMulti := rendererForCapabilities(true, false, true)
	mustErrIf(t, noMulti.MultiFilePick || !noMulti.FolderPick, "noMulti = %+v", noMulti)
	noFolder := rendererForCapabilities(true, true, false)
	mustErrIf(t, !noFolder.MultiFilePick || noFolder.FolderPick, "noFolder = %+v", noFolder)
	none := rendererForCapabilities(false, true, true)
	mustErrIf(t, none.MultiFilePick || none.FolderPick || none.FileDrop || none.Capabilities[nativeui.CapabilityFiles] == nativeui.SupportAvailable, "none = %+v", none)

	srcDir := t.TempDir()
	f1 := filepath.Join(srcDir, "a.txt")
	f2 := filepath.Join(srcDir, "b.txt")
	subDir := filepath.Join(srcDir, "sub")
	mustErr(t, os.Mkdir(subDir, 0o700))
	f3 := filepath.Join(subDir, "c.txt")
	mustErr(t, os.WriteFile(f1, []byte("one"), 0o600))
	mustErr(t, os.WriteFile(f2, []byte("two"), 0o600))
	mustErr(t, os.WriteFile(f3, []byte("three"), 0o600))

	multiPick := &files.MultiPick{Title: "Choose files", Extensions: []string{".txt"}, MaxFiles: 2, MaxBytes: 16, MaxTotalBytes: 32}
	var chosenPaths []string
	var chosenStatus nativeui.EffectStatus
	mgr := newFileManager(fileHost{
		dir:         t.TempDir(),
		activeOwner: func() (fileOwner, bool) { return fileOwner{id: 1}, true },
		openDialog: func(_ fileOwner, spec fileDialogSpec, done func(string, nativeui.EffectStatus)) fileDialogHandle {
			mustErrIf(t, spec.Kind != fileDialogSelectFolder, "folder dialog kind = %v", spec.Kind)
			done(srcDir, chosenStatus)
			return nil
		},
		openMultiDialog: func(_ fileOwner, spec fileDialogSpec, done func([]string, nativeui.EffectStatus)) fileDialogHandle {
			mustErrIf(t, spec.Kind != fileDialogOpenMultiple, "multi dialog kind = %v", spec.Kind)
			done(chosenPaths, chosenStatus)
			return nil
		},
		run:  func(fn func()) { fn() },
		post: func(fn func()) { fn() },
	})

	tr := filebridge.ClaimMultiImport("gtk-multi-ok", multiPick.MaxFiles, multiPick.MaxBytes, multiPick.MaxTotalBytes, multiPick.Accept)
	defer filebridge.Release("gtk-multi-ok")
	chosenPaths, chosenStatus = []string{f1, f2}, nativeui.EffectCompleted
	var res nativeui.FileResult
	mgr.StreamFile("gtk-multi-ok", nativeui.FileRequest{MultiPick: multiPick}, func(r nativeui.FileResult) { res = r })
	mustErrIf(t, res.Status != nativeui.EffectCompleted, "multi import status = %q", res.Status)
	handles := tr.BorrowMultiImport()
	mustErrIf(t, len(handles) != 2 || handles[0].Info().Name != "a.txt" || handles[1].Info().Name != "b.txt", "handles = %+v", handles)

	filebridge.ClaimMultiImport("gtk-multi-over", multiPick.MaxFiles, multiPick.MaxBytes, multiPick.MaxTotalBytes, multiPick.Accept)
	chosenPaths, chosenStatus = []string{f1, f2, f3}, nativeui.EffectCompleted
	mgr.StreamFile("gtk-multi-over", nativeui.FileRequest{MultiPick: multiPick}, func(r nativeui.FileResult) { res = r })
	mustErrIf(t, res.Status != nativeui.EffectFailed || filebridge.Check("gtk-multi-over") == nil, "over-limit multi import = %+v", res)

	filebridge.ClaimMultiImport("gtk-multi-empty", multiPick.MaxFiles, multiPick.MaxBytes, multiPick.MaxTotalBytes, multiPick.Accept)
	chosenPaths, chosenStatus = nil, nativeui.EffectCompleted
	mgr.StreamFile("gtk-multi-empty", nativeui.FileRequest{MultiPick: multiPick}, func(r nativeui.FileResult) { res = r })
	mustErrIf(t, res.Status != nativeui.EffectFailed || filebridge.Check("gtk-multi-empty") == nil, "empty multi import = %+v", res)

	folderPick := &files.FolderPick{Title: "Choose folder", Extensions: []string{".txt"}, MaxFiles: 4, MaxBytes: 16, MaxTotalBytes: 64, Recursive: true}
	trFolder := filebridge.ClaimMultiImport("gtk-folder-ok", folderPick.MaxFiles, folderPick.MaxBytes, folderPick.MaxTotalBytes, folderPick.Accept)
	defer filebridge.Release("gtk-folder-ok")
	chosenStatus = nativeui.EffectCompleted
	mgr.StreamFile("gtk-folder-ok", nativeui.FileRequest{FolderPick: folderPick}, func(r nativeui.FileResult) { res = r })
	mustErrIf(t, res.Status != nativeui.EffectCompleted, "folder import status = %q", res.Status)
	folderHandles := trFolder.BorrowMultiImport()
	mustErrIf(t, len(folderHandles) != 3 || folderHandles[0].Info().Name != "a.txt" || folderHandles[2].Info().Name != "sub/c.txt",
		"folder handles = %+v", folderHandles)

	noMultiMgr := newFileManager(fileHost{
		dir:         t.TempDir(),
		activeOwner: func() (fileOwner, bool) { return fileOwner{id: 1}, true },
	})
	filebridge.ClaimMultiImport("gtk-multi-unsup", multiPick.MaxFiles, multiPick.MaxBytes, multiPick.MaxTotalBytes, multiPick.Accept)
	noMultiMgr.StreamFile("gtk-multi-unsup", nativeui.FileRequest{MultiPick: multiPick}, func(r nativeui.FileResult) { res = r })
	mustErrIf(t, res.Status != nativeui.EffectUnsupported || filebridge.Check("gtk-multi-unsup") == nil, "missing multi dialog = %+v", res)

	_, _, bmStatus := buildFileDialogSpec(nativeui.FileRequest{ListBookmarks: &files.ListBookmarks{}}, true)
	mustErrIf(t, bmStatus != nativeui.EffectUnsupported, "bookmark status = %q", bmStatus)
}

func TestGTKClipboardImageAndFileSharePolicy(t *testing.T) {
	pngImg := testGTKClipboardPNG(t)
	backend := newFakeServiceBackend()
	mgr := newServiceManager(backend)
	shareBase := filepath.Join(t.TempDir(), "appdata")
	mustErr(t, os.Mkdir(shareBase, 0o700))
	mgr.shareBaseDir = shareBase
	now := time.Now()
	mgr.now = func() time.Time { return now }

	services := mgr.desktopServices()
	mustErrIf(t, services.WriteClipboardImage == nil || services.ReadClipboardImageAsync == nil || services.ShareFiles == nil,
		"missing GTK services: %+v", services)

	if res := services.WriteClipboardImage(sharing.ClipboardImage{MediaType: "image/png", Data: []byte("bad")}); res.Status != nativeui.EffectFailed || backend.clipboardTouched {
		t.Fatalf("invalid PNG write = %+v touched=%v", res, backend.clipboardTouched)
	}
	if res := services.WriteClipboardImage(*pngImg); res.Status != nativeui.EffectCompleted || len(backend.clipboardImageWrites) != 1 || !bytes.Equal(backend.clipboardImageWrites[0], pngImg.Data) {
		t.Fatalf("valid PNG write = %+v", res)
	}

	var readRes nativeui.ServiceResult
	services.ReadClipboardImageAsync(t.Context(), func(r nativeui.ServiceResult) { readRes = r })
	backend.imageReadDone(clipboardImageReadInput{data: pngImg.Data})
	mustErrIf(t, readRes.Status != nativeui.EffectCompleted || readRes.Clipboard == nil || readRes.Clipboard.Image == nil || !bytes.Equal(readRes.Clipboard.Image.Data, pngImg.Data),
		"PNG read = %+v", readRes)

	services.ReadClipboardImageAsync(t.Context(), func(r nativeui.ServiceResult) { readRes = r })
	backend.imageReadDone(clipboardImageReadInput{unsupported: true})
	mustErrIf(t, readRes.Status != nativeui.EffectUnsupported || readRes.Clipboard != nil, "non-PNG read = %+v", readRes)

	services.ReadClipboardImageAsync(t.Context(), func(r nativeui.ServiceResult) { readRes = r })
	backend.imageReadDone(clipboardImageReadInput{tooLong: true})
	mustErrIf(t, readRes.Status != nativeui.EffectFailed || readRes.Clipboard != nil, "oversized PNG read = %+v", readRes)

	services.ReadClipboardImageAsync(t.Context(), func(r nativeui.ServiceResult) { readRes = r })
	mgr.cancelOwner(backend.activeOwner)
	mustErrIf(t, readRes.Status != nativeui.EffectCancelled || backend.imageReadCancelCount != 1, "cancelled PNG read = %+v cancels=%d", readRes, backend.imageReadCancelCount)

	doc1 := files.Document{Name: "note.txt", MediaType: "text/plain", Data: []byte("hello gtk")}
	doc2 := files.Document{Name: "extra.txt", MediaType: "text/plain", Data: []byte("second")}
	var shareStatus nativeui.EffectStatus
	services.ShareFiles(sharing.Request{Title: "Two", Files: []files.Document{doc1, doc2}}, func(s nativeui.EffectStatus) { shareStatus = s })
	mustErrIf(t, shareStatus != nativeui.EffectUnsupported || backend.shareStarts != 0, "multi-file share = %q starts=%d", shareStatus, backend.shareStarts)

	services.ShareFiles(sharing.Request{Title: "WithText", Text: "caption", Files: []files.Document{doc1}}, func(s nativeui.EffectStatus) { shareStatus = s })
	mustErrIf(t, shareStatus != nativeui.EffectUnsupported || backend.shareStarts != 0, "text+file share = %q starts=%d", shareStatus, backend.shareStarts)

	services.ShareFiles(sharing.Request{Files: []files.Document{{Name: "../evil.txt", MediaType: "text/plain", Data: []byte("x")}}}, func(s nativeui.EffectStatus) { shareStatus = s })
	mustErrIf(t, shareStatus != nativeui.EffectFailed || backend.shareStarts != 0, "invalid share = %q starts=%d", shareStatus, backend.shareStarts)

	mgr.shareBaseDir = ""
	services.ShareFiles(sharing.Request{Files: []files.Document{doc1}}, func(s nativeui.EffectStatus) { shareStatus = s })
	mustErrIf(t, shareStatus != nativeui.EffectFailed || backend.shareStarts != 0, "missing base dir share = %q starts=%d", shareStatus, backend.shareStarts)

	symlinkBase := filepath.Join(t.TempDir(), "symbase")
	targetDir := filepath.Join(t.TempDir(), "elsewhere")
	mustErr(t, os.Mkdir(symlinkBase, 0o700))
	mustErr(t, os.Mkdir(targetDir, 0o700))
	if err := os.Symlink(targetDir, filepath.Join(symlinkBase, shareSubdirName)); err == nil {
		mgr.shareBaseDir = symlinkBase
		services.ShareFiles(sharing.Request{Files: []files.Document{doc1}}, func(s nativeui.EffectStatus) { shareStatus = s })
		mustErrIf(t, shareStatus != nativeui.EffectFailed || backend.shareStarts != 0, "symlink share root = %q starts=%d", shareStatus, backend.shareStarts)
	}

	if runtime.GOOS != "windows" {
		wideBase := filepath.Join(t.TempDir(), "widebase")
		mustErr(t, os.Mkdir(wideBase, 0o700))
		wideShare := filepath.Join(wideBase, shareSubdirName)
		mustErr(t, os.Mkdir(wideShare, 0o700))
		mustErr(t, os.Chmod(wideShare, 0o777))
		mgr.shareBaseDir = wideBase
		services.ShareFiles(sharing.Request{Files: []files.Document{doc1}}, func(s nativeui.EffectStatus) { shareStatus = s })
		mustErrIf(t, shareStatus != nativeui.EffectFailed || backend.shareStarts != 0, "world-writable share root = %q starts=%d", shareStatus, backend.shareStarts)
	}

	mgr.shareBaseDir = shareBase
	shareCount := 0
	services.ShareFiles(sharing.Request{Title: "One", Files: []files.Document{doc1}}, func(s nativeui.EffectStatus) {
		shareCount++
		shareStatus = s
	})
	mustErrIf(t, backend.shareStarts != 1 || backend.sharePath == "", "share did not stage file")
	stagedDir := filepath.Dir(backend.sharePath)
	info, err := os.Stat(backend.sharePath)
	mustErr(t, err)
	if runtime.GOOS != "windows" {
		mustErrIf(t, info.Mode().Perm() != 0o600, "staged file mode = %o", info.Mode().Perm())
		dirInfo, err := os.Stat(stagedDir)
		mustErr(t, err)
		mustErrIf(t, dirInfo.Mode().Perm() != 0o700, "staged dir mode = %o", dirInfo.Mode().Perm())
	}
	backend.shareDone(fileShareInput{ok: true})
	backend.shareDone(fileShareInput{cancelled: true})
	mustErrIf(t, shareStatus != nativeui.EffectCompleted || shareCount != 1, "completed share = %q count=%d", shareStatus, shareCount)
	_, err = os.Stat(backend.sharePath)
	mustErrIf(t, err != nil, "completed share removed staged file prematurely: %v", err)

	backend.shareSyncOutcome = &fileShareInput{ok: true}
	services.ShareFiles(sharing.Request{Files: []files.Document{doc1}}, func(s nativeui.EffectStatus) { shareStatus = s })
	backend.shareSyncOutcome = nil
	mustErrIf(t, shareStatus != nativeui.EffectCompleted, "sync completed share = %q", shareStatus)
	_, err = os.Stat(backend.sharePath)
	mustErrIf(t, err != nil, "sync completed share removed staged file prematurely: %v", err)

	services.ShareFiles(sharing.Request{Files: []files.Document{doc1}}, func(s nativeui.EffectStatus) { shareStatus = s })
	cancelDir := filepath.Dir(backend.sharePath)
	backend.shareDone(fileShareInput{cancelled: true})
	mustErrIf(t, shareStatus != nativeui.EffectCancelled, "cancelled share = %q", shareStatus)
	_, err = os.Stat(cancelDir)
	mustErrIf(t, !os.IsNotExist(err), "cancelled share leaked staged dir %s", cancelDir)

	services.ShareFiles(sharing.Request{Files: []files.Document{doc1}}, func(s nativeui.EffectStatus) { shareStatus = s })
	ownerLostDir := filepath.Dir(backend.sharePath)
	mgr.cancelOwner(backend.activeOwner)
	mustErrIf(t, shareStatus != nativeui.EffectCancelled, "owner-lost share = %q", shareStatus)
	_, err = os.Stat(ownerLostDir)
	mustErrIf(t, !os.IsNotExist(err), "owner-lost share leaked staged dir %s", ownerLostDir)

	oldTime := now.Add(-20 * time.Minute)
	mustErr(t, os.Chtimes(stagedDir, oldTime, oldTime))
	services.ShareFiles(sharing.Request{Files: []files.Document{doc1}}, func(s nativeui.EffectStatus) { shareStatus = s })
	backend.shareDone(fileShareInput{ok: true})
	_, err = os.Stat(stagedDir)
	mustErrIf(t, !os.IsNotExist(err), "expired staged dir was not pruned: %s", stagedDir)

	backend.fileLauncherUnavailable = true
	mustErrIf(t, mgr.desktopServices().ShareFiles != nil, "ShareFiles advertised when GtkFileLauncher is unavailable")
}

func TestGTKTrayMenuPolicy(t *testing.T) {
	mustErrIf(t, !validTrayName("Notes") || validTrayName("  ") || validTrayName("bad\x00name"), "validTrayName mismatch")
	mustErrIf(t, sanitizeTrayID("com.example.notes", "Notes") != "com.example.notes" || sanitizeTrayID("", "My App!") != "My_App_", "sanitizeTrayID mismatch")

	frame := nativeframe.Frame{
		Panes: []nativeframe.PaneView{{
			Key:     "editor#1",
			Level:   1,
			Primary: &nativeframe.ActionView{ID: "save", Label: "Save"},
			More:    []nativeframe.ActionView{{ID: "export", Label: "Export"}},
			NotificationAreaMenu: []nativeui.MenuEntry{
				{ActionID: "save", Label: "Save_note"},
				{ActionID: "missing", Label: "Ignored"},
				{ActionID: "save", Label: "Duplicate"},
				{ActionID: "export", Label: "Export"},
			},
		}},
	}
	ready := menuState{HasController: true}
	var next int32 = trayItemFirstAction
	snap, changed := projectTrayMenu(frame, ready, trayMenuSnapshot{Revision: 1}, &next)
	mustErrIf(t, !changed || len(snap.Entries) != 2 || snap.Entries[0].Label != "Save__note" || snap.Entries[1].ActionID != "export" || !snap.Enabled,
		"projected tray = %+v", snap)

	level, actionID, ok := resolveTrayAction(snap, frame, snap.Entries[0].ID, ready)
	mustErrIf(t, !ok || level != 1 || actionID != "save", "resolve valid tray action = (%d, %q, %v)", level, actionID, ok)

	busy := menuState{HasController: true, Busy: true}
	if _, _, ok := resolveTrayAction(snap, frame, snap.Entries[0].ID, busy); ok {
		t.Fatal("tray dispatched while busy")
	}
	sheet := menuState{HasController: true, Sheet: true}
	if _, _, ok := resolveTrayAction(snap, frame, snap.Entries[0].ID, sheet); ok {
		t.Fatal("tray dispatched under modal sheet")
	}
	snapDisabled, changed := projectTrayMenu(frame, busy, snap, &next)
	mustErrIf(t, !changed || snapDisabled.Enabled || snapDisabled.Entries[0].ID != snap.Entries[0].ID, "busy toggle changed IDs: %+v", snapDisabled)

	oldID := snap.Entries[0].ID
	frame2 := frame
	frame2.Panes = []nativeframe.PaneView{{
		Key:                  "editor#2",
		Level:                1,
		Primary:              &nativeframe.ActionView{ID: "save", Label: "Save"},
		NotificationAreaMenu: []nativeui.MenuEntry{{ActionID: "save", Label: "Save note"}},
	}}
	snap2, changed := projectTrayMenu(frame2, ready, snapDisabled, &next)
	mustErrIf(t, !changed || snap2.Entries[0].ID == oldID, "new screen reused stale tray ID %d", oldID)
	if _, _, ok := resolveTrayAction(snap2, frame2, oldID, ready); ok {
		t.Fatal("stale tray ID dispatched on newer screen")
	}
}

func TestMediaFallbacks(t *testing.T) {
	file := nativeui.Attachment{ID: "map", Name: "map.pdf", MediaType: "application/pdf", Size: 10, Destination: "/map"}
	pane := renderer.MapScreen(nativeui.Screen{Route: "/map", FilePreview: &nativeui.FilePreview{File: file},
		Components: []extension.Component{{ID: "bad", Name: media.Name, Payload: "invalid"}}})
	mustErrIf(t, len(pane.Media) != 1 || pane.Notice == "" || pane.Media[0].Preview.Notice == "" || pane.Media[0].Preview.File.Linked,
		"expected an inert file with fallback and omitted component notice")
}
