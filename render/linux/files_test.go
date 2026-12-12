package linux

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

type fakeDialogHandle struct {
	cancelled atomic.Bool
}

func (h *fakeDialogHandle) Cancel() { h.cancelled.Store(true) }

type fakeProgressHandle struct {
	mu       sync.Mutex
	stopping int
	closed   int
	onCancel func()
}

func (p *fakeProgressHandle) Stopping() {
	p.mu.Lock()
	p.stopping++
	p.mu.Unlock()
}

func (p *fakeProgressHandle) Close() {
	p.mu.Lock()
	p.closed++
	p.mu.Unlock()
}

func TestBuildFileFilterAndDialogSpec(t *testing.T) {
	if got := buildFileFilter(nil); got != nil {
		t.Fatalf("empty extensions returned filter %+v", got)
	}
	filter := buildFileFilter([]string{".TXT", ".md", ".txt", ".Pdf"})
	if filter == nil {
		t.Fatal("expected non-nil filter")
	}
	wantSuffixes := []string{"txt", "md", "pdf"}
	wantPatterns := []string{"*.txt", "*.md", "*.pdf"}
	if !slices.Equal(filter.Suffixes, wantSuffixes) || !slices.Equal(filter.Patterns, wantPatterns) {
		t.Fatalf("filter suffixes=%v patterns=%v, want %v %v", filter.Suffixes, filter.Patterns, wantSuffixes, wantPatterns)
	}
	if filter.Name != "*.txt, *.md, *.pdf" {
		t.Fatalf("filter name = %q", filter.Name)
	}

	// Pick dialog spec
	spec, title, status := buildFileDialogSpec(nativeui.FileRequest{
		ID:         "open",
		StreamPick: &files.StreamPick{Title: "Open archive", Extensions: []string{".BIN", ".tar"}, MaxBytes: 1024},
	}, true)
	if status != nativeui.EffectCompleted || spec.Kind != fileDialogOpen || spec.Title != "Open archive" ||
		title != "Importing file" || spec.AllowAll || spec.Filter == nil || !slices.Equal(spec.Filter.Patterns, []string{"*.bin", "*.tar"}) {
		t.Fatalf("unexpected open spec: spec=%+v title=%q status=%s", spec, title, status)
	}

	// Save dialog spec includes SuggestedName and optional extension filter with AllowAll.
	spec, title, status = buildFileDialogSpec(nativeui.FileRequest{
		ID:           "save",
		StreamExport: &files.StreamExport{Name: "Report.PDF", MediaType: "application/pdf"},
	}, true)
	if status != nativeui.EffectCompleted || spec.Kind != fileDialogSave || spec.SuggestedName != "Report.PDF" ||
		title != "Exporting file" || !spec.AllowAll || spec.Filter == nil || !slices.Equal(spec.Filter.Patterns, []string{"*.pdf"}) {
		t.Fatalf("unexpected save spec: spec=%+v title=%q status=%s", spec, title, status)
	}

	// Save without extension has no filter.
	spec, _, status = buildFileDialogSpec(nativeui.FileRequest{
		ID:           "save",
		StreamExport: &files.StreamExport{Name: "README", MediaType: "text/plain"},
	}, true)
	if status != nativeui.EffectCompleted || spec.Filter != nil || spec.SuggestedName != "README" {
		t.Fatalf("unexpected extensionless save spec: %+v status=%s", spec, status)
	}

	// Unsupported stream requests (MultiPick) report EffectUnsupported.
	_, _, status = buildFileDialogSpec(nativeui.FileRequest{
		ID:        "multi",
		MultiPick: &files.MultiPick{Title: "Open", MaxFiles: 2, MaxBytes: 16, MaxTotalBytes: 32},
	}, true)
	if status != nativeui.EffectUnsupported {
		t.Fatalf("multi-pick status = %s, want unsupported", status)
	}

	// Malformed requests with zero or multiple operations fail cleanly.
	_, _, status = buildFileDialogSpec(nativeui.FileRequest{
		ID:           "both",
		StreamPick:   &files.StreamPick{Title: "Open", MaxBytes: 16},
		StreamExport: &files.StreamExport{Name: "a.txt", MediaType: "text/plain"},
	}, true)
	if status != nativeui.EffectFailed {
		t.Fatalf("ambiguous request status = %s, want failed", status)
	}
	_, _, status = buildFileDialogSpec(nativeui.FileRequest{
		ID:           "bad-name",
		StreamExport: &files.StreamExport{Name: "../escape.txt", MediaType: "text/plain"},
	}, true)
	if status != nativeui.EffectFailed {
		t.Fatalf("path-traversal suggested name status = %s, want failed", status)
	}
}

func TestGTKCapabilityAdvertisementAndLegacyHelloDowngrade(t *testing.T) {
	newApp := func() (*nativeui.App, *nativeui.Runtime) {
		app, err := nativeui.New("/", nativeui.Route{
			Path: "/",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Home", Text: "Ready"}, nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return app, rt
	}

	t.Run("with file chooser advertises files/v1 stream and drop", func(t *testing.T) {
		app, rt := newApp()
		var gotHello *nativeui.Hello
		bound := nativeframe.App{
			Name: "GTK", ID: "dev.gofastr.gtk", Start: func(string) error { return nil }, Stop: func() error { return nil }, Root: app.Root,
			Command: func(payload string) (string, error) {
				var cmd nativeui.Command
				if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
					t.Fatal(err)
				}
				if cmd.Kind == "hello" {
					gotHello = cmd.Hello
				}
				return rt.CommandJSON(context.Background(), payload)
			},
		}
		mgr := newFileManager(fileHost{dir: t.TempDir()})
		surf := newFileSurface(&surface{}, mgr)
		c := nativeframe.NewController(rendererFor(true), bound, surf, func(work func() func()) { work()() })
		c.Start(t.TempDir())
		if !c.Started() || gotHello == nil {
			t.Fatalf("controller did not start: started=%t hello=%+v", c.Started(), gotHello)
		}
		if gotHello.Renderer != RendererName || gotHello.Capabilities[nativeui.CapabilityFiles] != nativeui.SupportAvailable {
			t.Fatalf("unexpected hello: %+v", gotHello)
		}
		if ops := gotHello.Operations[nativeui.CapabilityFiles]; !slices.Equal(ops, []string{nativeui.FileStreamOperation, nativeui.FileDropOperation}) {
			t.Fatalf("advertised files operations = %v, want [stream drop]", ops)
		}
	})

	t.Run("without file chooser omits files/v1 and stream", func(t *testing.T) {
		app, rt := newApp()
		var gotHello *nativeui.Hello
		bound := nativeframe.App{
			Name: "GTK", ID: "dev.gofastr.gtk", Start: func(string) error { return nil }, Stop: func() error { return nil }, Root: app.Root,
			Command: func(payload string) (string, error) {
				var cmd nativeui.Command
				if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
					t.Fatal(err)
				}
				if cmd.Kind == "hello" {
					gotHello = cmd.Hello
				}
				return rt.CommandJSON(context.Background(), payload)
			},
		}
		c := nativeframe.NewController(rendererFor(false), bound, &surface{}, func(work func() func()) { work()() })
		c.Start(t.TempDir())
		if !c.Started() || gotHello == nil {
			t.Fatalf("controller did not start: started=%t hello=%+v", c.Started(), gotHello)
		}
		if _, ok := gotHello.Capabilities[nativeui.CapabilityFiles]; ok || len(gotHello.Operations) != 0 {
			t.Fatalf("unexpected files advertisement without chooser: %+v", gotHello)
		}
	})

	t.Run("legacy runtime rejecting operations downgrades cleanly", func(t *testing.T) {
		app, rt := newApp()
		var hellos []*nativeui.Hello
		bound := nativeframe.App{
			Name: "GTK", ID: "dev.gofastr.gtk", Start: func(string) error { return nil }, Stop: func() error { return nil }, Root: app.Root,
			Command: func(payload string) (string, error) {
				var cmd nativeui.Command
				if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
					t.Fatal(err)
				}
				if cmd.Kind == "hello" {
					hellos = append(hellos, cmd.Hello)
					if len(cmd.Hello.Operations) > 0 {
						// Simulate an older Go runtime with DisallowUnknownFields
						// rejecting the "operations" field on Hello.
						return "", errors.New("nativeui: invalid command")
					}
				}
				return rt.CommandJSON(context.Background(), payload)
			},
		}
		mgr := newFileManager(fileHost{dir: t.TempDir()})
		surf := newFileSurface(&surface{}, mgr)
		c := nativeframe.NewController(rendererFor(true), bound, surf, func(work func() func()) { work()() })
		c.Start(t.TempDir())
		if !c.Started() {
			t.Fatal("controller did not start after legacy hello downgrade")
		}
		if len(hellos) != 2 || len(hellos[0].Operations[nativeui.CapabilityFiles]) == 0 || len(hellos[1].Operations) != 0 {
			t.Fatalf("expected initial hello with operations then downgraded hello without, got %+v", hellos)
		}
	})
}

func TestStreamFilesOpenAndSaveRoundTripNoPathLeak(t *testing.T) {
	workDir := t.TempDir()
	privateDir := t.TempDir()
	inputPath := filepath.Join(workDir, "secret-input-dir-payload.bin")
	outputPath := filepath.Join(workDir, "secret-output-target.bin")
	// Larger than bounded files.MaxBytes (1 MiB) to exercise multi-chunk streaming.
	payload := bytes.Repeat([]byte{0x41, 0x9f, 0x00, 0xee, 0x2b}, 260_003)
	if err := os.WriteFile(inputPath, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outputPath, []byte("prior destination"), 0o600); err != nil {
		t.Fatal(err)
	}

	var snapshot *files.Handle
	var savedDraft string
	defer func() { snapshot.Close() }()

	form := &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Label: "Body", Kind: "multiline", Value: "initial"}}}
	app, err := nativeui.New("/",
		nativeui.Route{
			Path: "/",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: "Main",
					Form:  form,
					Actions: []nativeui.Action{
						{ID: "open-sheet", Label: "Sheet"},
					},
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"open-sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/files"}}, nil
				},
			},
		},
		nativeui.Route{
			Path: "/files",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: "Files",
					Form:  form,
					Actions: []nativeui.Action{
						{ID: "import", Label: "Import"},
						{ID: "export", Label: "Export", Primary: true},
					},
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"import": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Files: &nativeui.FileRequest{
						ID: "import",
						StreamPick: &files.StreamPick{
							Title:      "Choose archive",
							Extensions: []string{".BIN"},
							MaxBytes:   2 << 20,
						},
					}}, nil
				},
				"export": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Files: &nativeui.FileRequest{
						ID: "export",
						StreamExport: &files.StreamExport{
							Name:      "exported.bin",
							MediaType: "application/octet-stream",
							Open:      func(context.Context) (io.ReadCloser, error) { return snapshot.Open() },
						},
					}}, nil
				},
			},
			Files: map[string]nativeui.FileRespond{
				"import": func(_ context.Context, req nativeui.Request, res nativeui.FileResult) (nativeui.Result, error) {
					snapshot = res.Handle
					savedDraft = req.Values["body"]
					return nativeui.Result{Announcement: "Imported"}, nil
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}

	var wireLog []string
	var outcomes []nativeui.EffectStatus
	bound := nativeframe.App{
		Name: "Files", ID: "dev.gofastr.files", Start: func(string) error { return nil }, Stop: func() error { return nil }, Root: app.Root,
		Command: func(payload string) (string, error) {
			wireLog = append(wireLog, payload)
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
				t.Fatal(err)
			}
			if cmd.Kind == "file-result" && cmd.FileResult != nil {
				outcomes = append(outcomes, cmd.FileResult.Status)
				if cmd.FileResult.File != nil {
					t.Errorf("stream file-result unexpectedly carried inline file data: %s", payload)
				}
			}
			reply, err := rt.CommandJSON(context.Background(), payload)
			wireLog = append(wireLog, reply)
			return reply, err
		},
	}

	activeOwner := fileOwner{sheet: false, id: 1}
	var seenOwners []fileOwner
	var seenSpecs []fileDialogSpec
	var nextChoice string
	var nextStatus nativeui.EffectStatus

	mgr := newFileManager(fileHost{
		dir: privateDir,
		activeOwner: func() (fileOwner, bool) {
			return activeOwner, true
		},
		openDialog: func(owner fileOwner, spec fileDialogSpec, done func(string, nativeui.EffectStatus)) fileDialogHandle {
			seenOwners = append(seenOwners, owner)
			seenSpecs = append(seenSpecs, spec)
			done(nextChoice, nextStatus)
			return &fakeDialogHandle{}
		},
		showProgress: func(fileOwner, string, func()) fileProgressHandle {
			return &fakeProgressHandle{}
		},
		post: func(fn func()) { fn() },
		run:  func(fn func()) { fn() },
	})
	surf := newFileSurface(&surface{}, mgr)
	c := nativeframe.NewController(rendererFor(true), bound, surf, func(work func() func()) { work()() })
	c.Start(privateDir)

	// Open the modal sheet and edit its form draft.
	c.Action(0, "open-sheet")
	activeOwner = fileOwner{sheet: true, id: 7}
	c.Edit(1, "body", "sheet draft")

	// 1. Cancelled open dialog.
	nextChoice, nextStatus = "", nativeui.EffectCancelled
	c.Action(1, "import")

	// 2. Successful streamed open (> 1 MiB).
	nextChoice, nextStatus = inputPath, nativeui.EffectCompleted
	c.Action(1, "import")
	if snapshot == nil || snapshot.Info().Name != filepath.Base(inputPath) || snapshot.Info().Size != int64(len(payload)) || savedDraft != "sheet draft" {
		t.Fatalf("imported handle=%v draft=%q", snapshot, savedDraft)
	}

	// Remove the original input file to prove export reads from the private snapshot.
	if err := os.Remove(inputPath); err != nil {
		t.Fatal(err)
	}

	// 3. Successful streamed save.
	nextChoice, nextStatus = outputPath, nativeui.EffectCompleted
	c.Action(1, "export")
	written, err := os.ReadFile(outputPath)
	if err != nil || sha256.Sum256(written) != sha256.Sum256(payload) {
		t.Fatalf("saved file mismatch: len=%d err=%v", len(written), err)
	}

	// Verify all dialog specs & sheet parenting.
	wantOutcomes := []nativeui.EffectStatus{nativeui.EffectCancelled, nativeui.EffectCompleted, nativeui.EffectCompleted}
	if !slices.Equal(outcomes, wantOutcomes) {
		t.Fatalf("outcomes = %v, want %v", outcomes, wantOutcomes)
	}
	if len(seenOwners) != 3 || seenOwners[0] != activeOwner || seenOwners[1] != activeOwner || seenOwners[2] != activeOwner {
		t.Fatalf("dialog owners = %+v, want all parented to sheet %+v", seenOwners, activeOwner)
	}
	if seenSpecs[2].Kind != fileDialogSave || seenSpecs[2].SuggestedName != "exported.bin" {
		t.Fatalf("save dialog spec = %+v", seenSpecs[2])
	}

	// Verify raw OS paths NEVER appeared in any JSON command or reply.
	for _, entry := range wireLog {
		for _, forbidden := range []string{workDir, privateDir, inputPath, outputPath, filepath.ToSlash(workDir)} {
			if strings.Contains(entry, forbidden) {
				t.Fatalf("raw OS path %q leaked into wire message: %s", forbidden, entry)
			}
		}
	}

	// Verify draft survived and scratch file is cleaned up on handle Close.
	state, ok := c.State(1)
	if !ok || !state.Dirty || state.Values["body"] != "sheet draft" {
		t.Fatalf("sheet draft was lost: %+v", state)
	}
	if err := snapshot.Close(); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(privateDir); err != nil || len(entries) != 0 {
		t.Fatalf("scratch files remained after Close: %v, %v", entries, err)
	}
}

func TestStreamImportRejectsOversizedNonRegularSymlinkAndMissing(t *testing.T) {
	workDir := t.TempDir()
	oversized := filepath.Join(workDir, "big.txt")
	if err := os.WriteFile(oversized, []byte("1234567890"), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(workDir, "real.txt")
	if err := os.WriteFile(target, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	symlink := filepath.Join(workDir, "link.txt")
	symlinkCreated := os.Symlink(target, symlink) == nil

	cases := []struct {
		name string
		path string
		skip bool
	}{
		{"oversized", oversized, false},
		{"directory", workDir, false},
		{"missing", filepath.Join(workDir, "missing.txt"), false},
		{"empty path", "", false},
		{"symlink", symlink, !symlinkCreated},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.skip {
				t.Skip("OS did not permit creating symlink fixture")
			}
			privateDir := t.TempDir()
			id := "gtk-" + tc.name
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
			mgr.StreamFile(id, nativeui.FileRequest{
				ID:         "open",
				StreamPick: &files.StreamPick{Title: "Open", MaxBytes: 4},
			}, func(res nativeui.FileResult) {
				got = append(got, res.Status)
			})
			mgr.wait()

			if !slices.Equal(got, []nativeui.EffectStatus{nativeui.EffectFailed}) {
				t.Fatalf("%s: outcomes = %v, want [failed]", tc.name, got)
			}
			if h := transfer.TakeImport(); h != nil {
				h.Close()
				t.Fatalf("%s: rejected input published a handle", tc.name)
			}
			if filebridge.Check(id) == nil {
				t.Fatalf("%s: bridge transfer was not released on failure", tc.name)
			}
			if entries, err := os.ReadDir(privateDir); err != nil || len(entries) != 0 {
				t.Fatalf("%s: scratch files remained: %v, %v", tc.name, entries, err)
			}
		})
	}
}

func TestControllerCloseSettlesFileBeforeLeaving(t *testing.T) {
	for _, tc := range []struct {
		name        string
		sheet       bool
		copying     bool
		keepEditing bool
	}{
		{name: "window chooser"},
		{name: "window copy", copying: true, keepEditing: true},
		{name: "sheet chooser", sheet: true, keepEditing: true},
		{name: "sheet copy", sheet: true, copying: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			form := &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Label: "Body", Kind: "text"}}}
			fileScreen := func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Editor", Form: form, Actions: []nativeui.Action{
					{ID: "sheet", Label: "Open sheet"}, {ID: "save", Label: "Save file"},
				}}, nil
			}
			actions := map[string]nativeui.Handle{
				"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/sheet"}}, nil
				},
				"save": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Files: &nativeui.FileRequest{
						ID: "save",
						StreamExport: &files.StreamExport{Name: "out.txt", MediaType: "text/plain",
							Open: func(context.Context) (io.ReadCloser, error) {
								return io.NopCloser(strings.NewReader("replacement")), nil
							}},
					}}, nil
				},
			}
			app, err := nativeui.New("/",
				nativeui.Route{Path: "/", Screen: fileScreen, Actions: actions},
				nativeui.Route{Path: "/sheet", Screen: fileScreen, Actions: actions})
			if err != nil {
				t.Fatal(err)
			}
			rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}

			var steps []string
			var outcome nativeui.EffectStatus
			bound := nativeframe.App{Name: "Files", Root: app.Root, Start: func(string) error { return nil }, Stop: func() error { return nil },
				Command: func(payload string) (string, error) {
					var cmd nativeui.Command
					if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
						t.Fatal(err)
					}
					steps = append(steps, cmd.Kind)
					if cmd.FileResult != nil {
						outcome = cmd.FileResult.Status
					}
					return rt.CommandJSON(t.Context(), payload)
				}}
			dialog := &fakeDialogHandle{}
			var choose func(string, nativeui.EffectStatus)
			var worker func()
			progress := &fakeProgressHandle{}
			dir := t.TempDir()
			dest := filepath.Join(dir, "out.txt")
			if err := os.WriteFile(dest, []byte("original"), 0o600); err != nil {
				t.Fatal(err)
			}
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
			if tc.keepEditing {
				surf.keep = ""
			}
			c := nativeframe.NewController(rendererFor(true), bound, newFileSurface(surf, mgr), func(work func() func()) { work()() })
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
				if worker == nil {
					t.Fatal("copy did not start")
				}
			}
			steps = nil
			closed, declined := false, false
			if tc.sheet {
				c.CloseSheet()
			} else {
				c.CloseWithCancel(func() { closed = true }, func() { declined = true })
			}
			if tc.copying {
				sheetOpen := c.Frame(false).Sheet != nil
				if progress.stopping != 1 || closed || declined || sheetOpen != tc.sheet || len(steps) != 0 {
					t.Errorf("close before copy settled: stopping=%d closed=%t declined=%t commands=%v", progress.stopping, closed, declined, steps)
				}
				worker()
			} else {
				if !dialog.cancelled.Load() {
					t.Error("close did not cancel chooser")
				}
				choose(dest, nativeui.EffectCompleted)
				if worker != nil {
					t.Fatal("late chooser result started a copy")
				}
			}
			// Each visible editor refreshes its media after settlement and
			// before the deferred close can ask about its draft.
			wantSteps := []string{"file-result", "complete", "render-media"}
			if tc.sheet {
				wantSteps = append(wantSteps, "render-media")
			}
			wantSteps = append(wantSteps, "leave")
			if !tc.keepEditing {
				wantSteps = append(wantSteps, "leave")
			}
			if len(steps) < len(wantSteps) || !slices.Equal(steps[:len(wantSteps)], wantSteps) {
				t.Errorf("commands %v, want prefix %v", steps, wantSteps)
			}
			wantClosed := !tc.sheet && !tc.keepEditing
			wantDeclined := !tc.sheet && tc.keepEditing
			wantSheet := tc.sheet && tc.keepEditing
			sheetOpen := c.Frame(false).Sheet != nil
			if outcome != nativeui.EffectCancelled || surf.asked != 1 || declined != wantDeclined || closed != wantClosed ||
				sheetOpen != wantSheet || c.Busy() || filebridge.Check(id) == nil {
				t.Errorf("close after settlement: outcome=%q prompts=%d closed=%t declined=%t busy=%t", outcome, surf.asked, closed, declined, c.Busy())
			}
			if tc.keepEditing {
				state, ok := c.State(level)
				if !ok || !state.Dirty || state.Values["body"] != "unsaved" {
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
			if err := os.WriteFile(dest, []byte("original"), 0o600); err != nil {
				t.Fatal(err)
			}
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
			mgr.File(nativeui.FileRequest{Export: &files.Document{Name: "out.txt", MediaType: "text/plain", Data: []byte("replacement")}},
				func(result nativeui.FileResult) { outcome = result })
			if worker == nil {
				t.Fatal("copy did not start")
			}
			if tc.commit {
				worker()
			}
			mgr.ownerLost(owner)
			if !tc.commit {
				worker()
			}
			if posted == nil {
				t.Fatal("worker did not post a result")
			}
			posted()
			if outcome.Status != tc.wantStatus {
				t.Errorf("save outcome = %q, want %q", outcome.Status, tc.wantStatus)
			}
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
		if err := os.WriteFile(dest, []byte("keep-me"), 0o600); err != nil {
			t.Fatal(err)
		}
		id := t.Name()
		readStarted := make(chan struct{})
		sourceClosed := atomic.Int32{}
		filebridge.ClaimExport(id, func(ctx context.Context) (io.ReadCloser, error) {
			return &blockingSource{
				ctx:     ctx,
				started: readStarted,
				closed:  &sourceClosed,
			}, nil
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
		mgr.StreamFile(id, nativeui.FileRequest{
			ID:           "export",
			StreamExport: &files.StreamExport{Name: "out.bin", MediaType: "application/octet-stream"},
		}, func(res nativeui.FileResult) {
			got = append(got, res.Status)
		})

		<-readStarted
		if prog == nil {
			t.Fatal("progress dialog was not shown")
		}
		prog.onCancel()
		if prog.stopping != 1 {
			t.Fatalf("expected Stopping() once, got %d", prog.stopping)
		}

		select {
		case fn := <-uiQueue:
			fn()
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for worker completion")
		}
		mgr.wait()

		if !slices.Equal(got, []nativeui.EffectStatus{nativeui.EffectCancelled}) {
			t.Fatalf("outcomes = %v, want [cancelled]", got)
		}
		if prog.closed != 1 || sourceClosed.Load() != 1 {
			t.Fatalf("progress closed=%d source closed=%d", prog.closed, sourceClosed.Load())
		}
		if data, err := os.ReadFile(dest); err != nil || string(data) != "keep-me" {
			t.Fatalf("destination corrupted: %q %v", data, err)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
			t.Fatalf("temporary export file leaked: %v %v", entries, err)
		}
	})

	t.Run("sheet close cancels chooser and discards late dialog result", func(t *testing.T) {
		sheetOwner := fileOwner{sheet: true, id: 2}
		id := t.Name()
		filebridge.ClaimImport(id, 1024, func(string, string) error { return nil })
		defer filebridge.Release(id)

		var dialog *fakeDialogHandle
		var fireDialog func(string, nativeui.EffectStatus)
		workerRan := false
		mgr := newFileManager(fileHost{
			dir:         t.TempDir(),
			activeOwner: func() (fileOwner, bool) { return sheetOwner, true },
			openDialog: func(_ fileOwner, _ fileDialogSpec, done func(string, nativeui.EffectStatus)) fileDialogHandle {
				dialog = &fakeDialogHandle{}
				fireDialog = done
				return dialog
			},
			run: func(fn func()) { workerRan = true; fn() },
		})

		var got []nativeui.EffectStatus
		mgr.StreamFile(id, nativeui.FileRequest{
			ID:         "open",
			StreamPick: &files.StreamPick{Title: "Open", MaxBytes: 1024},
		}, func(res nativeui.FileResult) {
			got = append(got, res.Status)
		})

		mgr.ownerLost(sheetOwner)
		if !dialog.cancelled.Load() {
			t.Fatal("native dialog was not cancelled when sheet closed")
		}
		// Late dialog callback arriving after sheet close must be discarded.
		fireDialog("/should/never/be/opened", nativeui.EffectCompleted)
		if workerRan || !slices.Equal(got, []nativeui.EffectStatus{nativeui.EffectCancelled}) {
			t.Fatalf("workerRan=%t outcomes=%v, want false [cancelled]", workerRan, got)
		}
		if filebridge.Check(id) == nil {
			t.Fatal("filebridge transfer was not released on sheet close")
		}
	})

	t.Run("window close cancels worker joins goroutine and discards late result", func(t *testing.T) {
		privateDir := t.TempDir()
		dest := filepath.Join(t.TempDir(), "out.bin")
		if err := os.WriteFile(dest, []byte("original"), 0o600); err != nil {
			t.Fatal(err)
		}
		id := t.Name()
		readStarted := make(chan struct{})
		workerExited := atomic.Bool{}
		sourceClosed := atomic.Int32{}
		filebridge.ClaimExport(id, func(ctx context.Context) (io.ReadCloser, error) {
			return &blockingSource{
				ctx:     ctx,
				started: readStarted,
				closed:  &sourceClosed,
			}, nil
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
			post: func(fn func()) {
				postMu.Lock()
				posted = append(posted, fn)
				postMu.Unlock()
			},
			run: func(fn func()) {
				go func() {
					defer workerExited.Store(true)
					fn()
				}()
			},
		})

		answered := atomic.Int32{}
		mgr.StreamFile(id, nativeui.FileRequest{
			ID:           "export",
			StreamExport: &files.StreamExport{Name: "out.bin", MediaType: "application/octet-stream"},
		}, func(nativeui.FileResult) {
			answered.Add(1)
		})

		<-readStarted
		mgr.closeAll()
		if !workerExited.Load() {
			t.Fatal("closeAll returned before background worker exited")
		}
		// Run any queued post callback to confirm late results are discarded.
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
}

func TestStreamExportCommitNotCancelledAfterRename(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "tmp")
	dst := filepath.Join(dir, "dst")
	if err := os.WriteFile(src, []byte("final"), 0o600); err != nil {
		t.Fatal(err)
	}
	id := t.Name()
	filebridge.ClaimExport(id, func(context.Context) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("final")), nil
	})
	defer filebridge.Release(id)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	task := &fileTask{id: id, isStream: true, ctx: ctx, cancel: cancel}
	if err := task.commitRename(func() error { return os.Rename(src, dst) }); err != nil {
		t.Fatalf("commitRename failed: %v", err)
	}
	if task.requestCancel() || !task.isCommitted() {
		t.Fatal("cancel should not overturn an already committed export")
	}
	if data, err := os.ReadFile(dst); err != nil || string(data) != "final" {
		t.Fatalf("dst = %q %v", data, err)
	}
}

func TestFileManagerRejectsHiddenOrBusyOwnerAndSupportsBoundedDocuments(t *testing.T) {
	// Hidden/inactive owner refuses without opening a dialog.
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
	hiddenMgr.StreamFile("id-hidden", nativeui.FileRequest{
		ID:         "open",
		StreamPick: &files.StreamPick{Title: "Open", MaxBytes: 16},
	}, func(res nativeui.FileResult) { hiddenStatus = res.Status })
	if dialogOpened || hiddenStatus != nativeui.EffectCancelled {
		t.Fatalf("hidden owner: dialogOpened=%t status=%s", dialogOpened, hiddenStatus)
	}

	// Bounded Pick and Export through FileSurface.
	dir := t.TempDir()
	inPath := filepath.Join(dir, "note.txt")
	outPath := filepath.Join(dir, "saved.txt")
	if err := os.WriteFile(inPath, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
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
	var picked nativeui.FileResult
	mgr.File(nativeui.FileRequest{
		ID:   "pick",
		Pick: &files.Pick{Title: "Pick", Extensions: []string{".txt"}, MaxBytes: 64},
	}, func(res nativeui.FileResult) { picked = res })
	if picked.Status != nativeui.EffectCompleted || picked.File == nil || string(picked.File.Data) != "hello" {
		t.Fatalf("bounded pick = %+v", picked)
	}

	chosen = outPath
	var saved nativeui.FileResult
	mgr.File(nativeui.FileRequest{
		ID:     "export",
		Export: &files.Document{Name: "saved.txt", MediaType: "text/plain", Data: []byte("world")},
	}, func(res nativeui.FileResult) { saved = res })
	if saved.Status != nativeui.EffectCompleted {
		t.Fatalf("bounded export = %+v", saved)
	}
	if data, err := os.ReadFile(outPath); err != nil || string(data) != "world" {
		t.Fatalf("bounded export wrote %q %v", data, err)
	}
}

type blockingSource struct {
	ctx     context.Context
	started chan struct{}
	once    sync.Once
	closed  *atomic.Int32
}

func (s *blockingSource) Read(p []byte) (int, error) {
	s.once.Do(func() { close(s.started) })
	<-s.ctx.Done()
	return 0, s.ctx.Err()
}

func (s *blockingSource) Close() error {
	s.closed.Add(1)
	return nil
}
