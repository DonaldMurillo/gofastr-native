package tui

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/examples/notes/notesnative"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/renderertest"
	"github.com/DonaldMurillo/gofastr-native/tui/input"
	"github.com/DonaldMurillo/gofastr-native/tui/view"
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

func keyRune(r rune) input.Key { return input.Key{Code: input.KeyRune, Rune: r} }

func keyCode(c input.KeyCode) input.Key { return input.Key{Code: c} }

func typeText(s *Session, text string) {
	for _, r := range text {
		s.HandleKey(keyRune(r))
	}
}

func sendKeys(s *Session, keys ...input.Key) {
	for _, k := range keys {
		s.HandleKey(k)
	}
}

func mustUI(t *testing.T, root string, routes ...nativeui.Route) *nativeui.App {
	t.Helper()
	ui, err := nativeui.New(root, routes...)
	mustErr(t, err)
	return ui
}

func newRuntimeApp(t *testing.T, ui *nativeui.App, drafts behavior.DraftStore) (App, *nativeui.Runtime, *[]string) {
	t.Helper()
	var rt *nativeui.Runtime
	var seenKinds []string
	app := App{
		Name: "Fixture", ID: "com.example.fixture",
		Start: func(string) error {
			var err error
			rt, err = nativeui.NewRuntime(ui, nativeui.RuntimeOptions{Drafts: drafts})
			return err
		},
		Stop: func() error { rt = nil; return nil },
		Root: func() string { return "/home" },
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err == nil {
				seenKinds = append(seenKinds, cmd.Kind)
			}
			if rt == nil {
				return "", errors.New("runtime stopped")
			}
			return rt.CommandJSON(context.Background(), payload)
		},
	}
	return app, rt, &seenKinds
}

func startSession(t *testing.T, app App, opts Options) *Session {
	t.Helper()
	s := NewSession(app, opts)
	s.Start(t.TempDir())
	t.Cleanup(func() { _ = s.Shutdown() })
	return s
}

func TestHelloNegotiationAndCapabilityAdvertisement(t *testing.T) {
	ui := mustUI(t, "/home", nativeui.Route{
		Path: "/home",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Home", Text: "Welcome"}, nil
		},
	})
	t.Run("default omits clipboard", func(t *testing.T) {
		drafts, err := behavior.NewFileDraftStore(t.TempDir())
		mustErr(t, err)
		app, _, seen := newRuntimeApp(t, ui, drafts)
		s := NewSession(app, Options{})
		s.Start(t.TempDir())
		s.Render(80, 24)
		contract, ok := s.Contract()
		if !ok || contract.Renderer != RendererName {
			t.Fatalf("contract ok=%v renderer=%q, want %q", ok, contract.Renderer, RendererName)
		}
		for _, capName := range []nativeui.Capability{
			nativeui.CapabilityNavigation, nativeui.CapabilityEditor, nativeui.CapabilityDrafts,
			nativeui.CapabilitySheets, nativeui.CapabilityAnnouncement, nativeui.CapabilityPresentation,
			nativeui.CapabilityTable, nativeui.CapabilityNumberField, nativeui.CapabilitySecureTextField,
			nativeui.CapabilitySlider, nativeui.CapabilityProgress, nativeui.CapabilityListReorder,
		} {
			if contract.Capabilities[capName] != nativeui.SupportAvailable {
				t.Errorf("capability %s = %q, want available", capName, contract.Capabilities[capName])
			}
		}
		mustErrIf(t, contract.Capabilities[nativeui.CapabilityClipboard] == nativeui.SupportAvailable, "clipboard/v1 must not be advertised without clipboard callbacks")
		mustErrf(t, s.Shutdown(), "shutdown")
		if !slices.Contains(*seen, "disconnect") {
			t.Fatalf("expected clean disconnect command on shutdown; saw %v", *seen)
		}
	})
	t.Run("explicit clipboard callbacks advertise operations", func(t *testing.T) {
		app, _, _ := newRuntimeApp(t, ui, nil)
		s := startSession(t, app, Options{ClipboardWrite: func(string) bool { return true }, ClipboardRead: func() (string, error) { return "hello", nil }})
		contract, ok := s.Contract()
		mustErrIf(t, !ok || contract.Capabilities[nativeui.CapabilityClipboard] != nativeui.SupportAvailable, "clipboard/v1 should be available: ok=%v contract=%+v", ok, contract)
		if contract.OperationSupport(nativeui.CapabilityClipboard, sharing.ClipboardWrite) != nativeui.SupportAvailable ||
			contract.OperationSupport(nativeui.CapabilityClipboard, sharing.ClipboardRead) != nativeui.SupportAvailable {
			t.Fatalf("unexpected clipboard operations: %+v", contract.Operations)
		}
	})
}

func TestLegacyHelloDowngrade(t *testing.T) {
	ui := mustUI(t, "/home", nativeui.Route{
		Path: "/home",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Legacy Home", Text: "Connected"}, nil
		},
	})
	protoErr := func(msg string) (string, error) {
		b, _ := json.Marshal(nativeui.Reply{Version: nativeui.ProtocolVersion, Error: &nativeui.ActionError{Code: "protocol", Message: msg}})
		return string(b), nil
	}
	t.Run("rejects operations then rejects extended caps", func(t *testing.T) {
		drafts, err := behavior.NewFileDraftStore(t.TempDir())
		mustErr(t, err)
		base, _, _ := newRuntimeApp(t, ui, drafts)
		rawCmd := base.Command
		base.Command = func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err == nil && cmd.Kind == "hello" && cmd.Hello != nil {
				if len(cmd.Hello.Operations) > 0 {
					return protoErr("nativeui: unknown operations field")
				}
				if _, hasTable := cmd.Hello.Capabilities[nativeui.CapabilityTable]; hasTable {
					return protoErr(`nativeui: invalid capability "table/v1"`)
				}
			}
			return rawCmd(payload)
		}
		s := startSession(t, base, Options{ClipboardWrite: func(string) bool { return true }})
		s.Render(80, 24)
		if !s.Controller().Started() || s.HelloAttempts() != 3 {
			t.Fatalf("started=%v hello attempts=%d, want true, 3", s.Controller().Started(), s.HelloAttempts())
		}
		contract, ok := s.Contract()
		if !ok || contract.Capabilities[nativeui.CapabilityClipboard] == nativeui.SupportAvailable || contract.Capabilities[nativeui.CapabilityDrafts] != nativeui.SupportAvailable {
			t.Fatalf("unexpected downgraded contract: ok=%v %+v", ok, contract.Capabilities)
		}
		if _, hasTable := contract.Capabilities[nativeui.CapabilityTable]; hasTable {
			t.Fatal("downgraded hello must not retain rejected table/v1")
		}
		if !strings.Contains(s.ScreenText(), "Legacy Home") {
			t.Fatalf("screen missing Legacy Home:\n%s", s.ScreenText())
		}
	})
	t.Run("incompatible protocol version does not silently downgrade", func(t *testing.T) {
		base, _, _ := newRuntimeApp(t, ui, nil)
		base.Command = func(string) (string, error) { return protoErr("nativeui: incompatible mobile protocol") }
		s := startSession(t, base, Options{})
		if s.Controller().Started() || s.HelloAttempts() != 1 {
			t.Fatalf("started=%v attempts=%d, want false, 1", s.Controller().Started(), s.HelloAttempts())
		}
	})
}

func TestPreTUIRuntimeRequiresRebuild(t *testing.T) {
	var commands []string
	app := App{
		Start: func(string) error { return nil }, Stop: func() error { return nil }, Root: func() string { return "/home" },
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
				return "", err
			}
			commands = append(commands, cmd.Kind)
			mustErrIf(t, cmd.Kind != "hello" || cmd.Hello == nil || cmd.Hello.Renderer != "tui", "unexpected command to legacy runtime: %s", payload)
			return `{"version":1,"revision":0,"error":{"code":"protocol","message":"nativeui: unknown renderer"},"changed":false}`, nil
		},
	}
	s := startSession(t, app, Options{})
	if s.Controller().Started() || s.HelloAttempts() != 1 || !slices.Equal(commands, []string{"hello"}) {
		t.Fatalf("started=%v attempts=%d commands=%v", s.Controller().Started(), s.HelloAttempts(), commands)
	}
	mustErrIf(t, len(s.alerts) != 1 || !strings.Contains(s.alerts[0], "Rebuild the app with a nativeui runtime that supports tui."), "missing upgrade instruction: %v", s.alerts)
}

func TestClipboardCallbacksOSC52BackgroundAndUnsupportedService(t *testing.T) {
	var copied, readVal, osc52Seq string
	var readOutcome, writeOutcome, unsupportedOutcome nativeui.ServiceResult
	ui := mustUI(t, "/home", nativeui.Route{
		Path: "/home",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Services", Text: "Clipboard and service tests",
				Actions: []nativeui.Action{{ID: "copy", Label: "Copy", Primary: true}, {ID: "paste", Label: "Paste"}, {ID: "share", Label: "Share"}},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"copy": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "clip-write", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWrite, Text: "terminal-secret"}}}, nil
			},
			"paste": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "clip-read", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardRead}}}, nil
			},
			"share": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "share-text", Share: &sharing.Request{Title: "Hi", Text: "Body"}}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"clip-write": func(_ context.Context, _ nativeui.Request, res nativeui.ServiceResult) (nativeui.Result, error) {
				writeOutcome = res
				return nativeui.Result{Announcement: "Copy settled: " + string(res.Status)}, nil
			},
			"clip-read": func(_ context.Context, _ nativeui.Request, res nativeui.ServiceResult) (nativeui.Result, error) {
				readOutcome = res
				if res.Clipboard != nil {
					readVal = res.Clipboard.Text
				}
				return nativeui.Result{Announcement: "Paste settled: " + string(res.Status)}, nil
			},
			"share-text": func(_ context.Context, _ nativeui.Request, res nativeui.ServiceResult) (nativeui.Result, error) {
				unsupportedOutcome = res
				return nativeui.Result{Announcement: "Share settled: " + string(res.Status)}, nil
			},
		},
	})
	if seq, err := EncodeOSC52("hello"); err != nil || seq != "\x1b]52;c;"+base64.StdEncoding.EncodeToString([]byte("hello"))+"\x07" {
		t.Fatalf("EncodeOSC52 = %q, err=%v", seq, err)
	}
	if _, err := EncodeOSC52(strings.Repeat("a", MaxOSC52Bytes+1)); err == nil {
		t.Fatal("oversized OSC 52 payload was accepted")
	}
	if _, err := EncodeOSC52("bad\x00nul"); err == nil {
		t.Fatal("NUL byte in OSC 52 payload was accepted")
	}
	app, _, _ := newRuntimeApp(t, ui, nil)
	s := startSession(t, app, Options{
		OSC52Write:    func(sequence string) bool { osc52Seq, copied = sequence, "ok"; return true },
		ClipboardRead: func() (string, error) { return "from-host", nil },
	})
	s.Render(80, 24)
	s.Controller().Action(0, "copy")
	s.Render(80, 24)
	mustErrIf(t, copied != "ok" || writeOutcome.Status != nativeui.EffectCompleted || !strings.HasPrefix(osc52Seq, "\x1b]52;c;") || !strings.HasSuffix(osc52Seq, "\x07"),
		"foreground OSC 52 copy failed: copied=%q outcome=%+v seq=%q", copied, writeOutcome, osc52Seq)
	s.Controller().Action(0, "paste")
	s.Render(80, 24)
	mustErrIf(t, readOutcome.Status != nativeui.EffectCompleted || readVal != "from-host", "foreground clipboard read failed: outcome=%+v val=%q", readOutcome, readVal)
	s.HandleEvent(input.Focus{Focused: false})
	mustErrIf(t, s.Focused(), "expected unfocused state")
	readOutcome, writeOutcome = nativeui.ServiceResult{}, nativeui.ServiceResult{}
	s.Controller().Action(0, "paste")
	s.Controller().Action(0, "copy")
	if readOutcome.Status != nativeui.EffectDenied || writeOutcome.Status != nativeui.EffectFailed {
		t.Fatalf("background statuses: read=%q write=%q, want denied/failed", readOutcome.Status, writeOutcome.Status)
	}
	s.HandleEvent(input.Focus{Focused: true})
	s.Controller().Action(0, "share")
	s.Render(80, 24)
	if unsupportedOutcome.Status != nativeui.EffectUnsupported || !strings.Contains(s.Frame().Status, "unsupported") {
		t.Fatalf("unsupported sharing: outcome=%+v status=%q", unsupportedOutcome, s.Frame().Status)
	}
	mustErrIf(t, s.DesktopServices().ShareText != nil, "ShareText must be nil when unconfigured")
	app2, _, _ := newRuntimeApp(t, ui, nil)
	s2 := startSession(t, app2, Options{})
	mustErrIf(t, s2.DesktopServices().WriteClipboard != nil || s2.DesktopServices().ReadClipboard != nil, "unconfigured session must not expose clipboard handlers")
}

func TestFocusOrderDisabledRowRefusalAndBusyGating(t *testing.T) {
	actionCount := 0
	ui := mustUI(t, "/home",
		nativeui.Route{
			Path: "/home",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: "Items", Actions: []nativeui.Action{{ID: "ping", Label: "Ping", Primary: true}},
					List: &nativeui.List{Rows: []nativeui.Row{
						{ID: "disabled", Title: "Locked Row", Destination: "/detail", Disabled: true},
						{ID: "enabled", Title: "Open Row", Destination: "/detail"},
					}},
				}, nil
			},
			Actions: map[string]nativeui.Handle{"ping": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				actionCount++
				return nativeui.Result{Announcement: "Pong"}, nil
			}},
		},
		nativeui.Route{
			Path: "/detail",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: "Detail",
					Form: &nativeui.Form{Fields: []nativeui.Field{
						{Key: "locked", Label: "Locked", Kind: "text", Value: "immutable", Disabled: true},
						{Key: "name", Label: "Name", Kind: "text", Required: true},
						{Key: "secret", Label: "PIN", Kind: nativeui.FieldSecureText},
					}},
					Actions: []nativeui.Action{{ID: "save", Label: "Save", Primary: true, Commit: true}},
				}, nil
			},
			Actions: map[string]nativeui.Handle{"save": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
				actionCount++
				if req.Values["name"] == "" {
					return nativeui.Result{}, &nativeui.ActionError{Code: "validation", Message: "Fix the highlighted fields.", Fields: map[string]string{"name": "Required."}}
				}
				return nativeui.Result{Announcement: "Saved " + req.Values["name"]}, nil
			}},
		},
	)
	var queued []func()
	holdQueue := false
	app, _, _ := newRuntimeApp(t, ui, nil)
	s := newSession(app, Options{SplitWidth: 120}, sessionHooks{
		run: func(work func() func()) {
			run := func() {
				if done := work(); done != nil {
					done()
				}
			}
			if holdQueue {
				queued = append(queued, run)
				return
			}
			run()
		},
	})
	s.Start(t.TempDir())
	defer s.Shutdown()
	s.Render(80, 24)
	s.HandleKey(keyCode(input.KeyEnter))
	if s.Controller().Depth() != 1 || !strings.Contains(s.ScreenText(), "[disabled]") {
		t.Fatalf("disabled row check failed: depth=%d\n%s", s.Controller().Depth(), s.ScreenText())
	}
	holdQueue = true
	s.Controller().Action(0, "ping")
	s.Render(80, 24)
	if !s.Controller().Busy() || !strings.Contains(s.ScreenText(), "[busy]") {
		t.Fatalf("expected busy indicator: busy=%v\n%s", s.Controller().Busy(), s.ScreenText())
	}
	s.Controller().Action(0, "ping")
	s.HandleKey(keyRune('q'))
	mustErrIf(t, s.QuitRequested(), "q must be gated while busy")
	holdQueue = false
	for len(queued) > 0 {
		fn := queued[0]
		queued = queued[1:]
		fn()
	}
	s.Render(80, 24)
	if actionCount != 1 || !strings.Contains(s.ScreenText(), "Pong") {
		t.Fatalf("busy gate/announcement: count=%d\n%s", actionCount, s.ScreenText())
	}
	sendKeys(s, keyCode(input.KeyDown), keyCode(input.KeyEnter))
	if s.Controller().Depth() != 2 {
		t.Fatalf("expected navigation to /detail; depth=%d", s.Controller().Depth())
	}
	if f := s.Tree().Focused(); f == nil || f.Key() != "fld-"+s.Frame().Panes[0].Key+"-name" {
		t.Fatalf("initial form focus = %v, want name field", f)
	}
	s.HandleKey(keyCode(input.KeyTab))
	typeText(s, "9876")
	if screen := s.ScreenText(); strings.Contains(screen, "9876") || !strings.Contains(screen, "••••") {
		t.Fatalf("secure text masking failed:\n%s", screen)
	}
	s.HandleKey(input.Key{Code: input.KeyTab, Mods: input.ModShift})
	if got := s.Tree().Focused().Key(); !strings.HasSuffix(got, "-name") {
		t.Fatalf("Shift+Tab focus = %q, want name field", got)
	}
	for range 10 {
		if f := s.Tree().Focused(); f != nil && strings.HasSuffix(f.Key(), "-locked") {
			t.Fatalf("Tab cycle focused disabled field %q", f.Key())
		}
		s.HandleKey(keyCode(input.KeyTab))
	}
}

func TestDestructivePresentationAndDirtyQuitGuards(t *testing.T) {
	chosen := ""
	ui := mustUI(t, "/home", nativeui.Route{
		Path: "/home",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Editor",
				Form: &nativeui.Form{
					Fields: []nativeui.Field{{Key: "title", Label: "Title", Kind: "text"}},
					Draft:  &nativeui.Draft{Title: "Keep your draft?", KeepEditing: "Keep Editing", KeepDraft: "Keep Draft", Discard: "Discard"},
				},
				Actions: []nativeui.Action{{ID: "erase", Label: "Erase"}},
			}, nil
		},
		Actions: map[string]nativeui.Handle{"erase": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Presentation: &nativeui.Presentation{
				ID: "confirm-erase", Kind: nativeui.PresentationAlert, Title: "Erase all data?", Message: "This cannot be undone.", Dismissible: false,
				Choices: []nativeui.PresentationChoice{{ID: "wipe", Label: "Erase Now", Role: "destructive"}, {ID: "purge", Label: "Purge", Role: "destructive"}},
			}}, nil
		}},
		Presentations: map[string]nativeui.Respond{"confirm-erase": func(_ context.Context, _ nativeui.Request, resp nativeui.PresentationResult) (nativeui.Result, error) {
			chosen = resp.Choice
			return nativeui.Result{Announcement: "Erased via " + resp.Choice}, nil
		}},
	})
	app, _, seen := newRuntimeApp(t, ui, nil)
	s := NewSession(app, Options{})
	s.Start(t.TempDir())
	s.Render(80, 24)
	s.Controller().Action(0, "erase")
	s.Render(80, 24)
	mustErrIf(t, s.presenting == nil, "expected presentation modal")
	sendKeys(s, keyCode(input.KeyEscape), keyCode(input.KeyEnter))
	if chosen != "" || s.presenting == nil {
		t.Fatalf("Esc or bare Enter activated destructive choice: chosen=%q presenting=%v", chosen, s.presenting)
	}
	sendKeys(s, keyCode(input.KeyTab), keyCode(input.KeyEnter))
	if chosen != "wipe" || s.presenting != nil {
		t.Fatalf("expected destructive choice wipe: chosen=%q presenting=%v", chosen, s.presenting)
	}
	ctrlC := input.Key{Code: input.KeyRune, Rune: 'c', Mods: input.ModCtrl}
	s.Controller().Edit(0, "title", "Unsaved work")
	s.Render(80, 24)
	s.HandleKey(ctrlC)
	if s.asking == nil || s.QuitRequested() {
		t.Fatalf("Ctrl+C on dirty form: asking=%v quit=%v", s.asking, s.QuitRequested())
	}
	s.HandleKey(keyCode(input.KeyEnter))
	if s.asking != nil || s.QuitRequested() {
		t.Fatalf("Keep Editing should stay open: asking=%v quit=%v", s.asking, s.QuitRequested())
	}
	s.HandleKey(ctrlC)
	mustErrIf(t, s.asking == nil, "second Ctrl+C on dirty form must open leave prompt")
	sendKeys(s, keyCode(input.KeyRight), keyCode(input.KeyRight), keyCode(input.KeyEnter))
	mustErrIf(t, !s.QuitRequested(), "choosing Discard should allow clean quit")
	if err := s.Shutdown(); err != nil || !slices.Contains(*seen, "disconnect") {
		t.Fatalf("shutdown err=%v seen=%v", err, *seen)
	}
}

func TestResizeRelayoutWideAndNarrow(t *testing.T) {
	ui := mustUI(t, "/home",
		nativeui.Route{
			Path: "/home",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Catalog", List: &nativeui.List{Rows: []nativeui.Row{
					{ID: "a", Title: "Alpha", Destination: "/item/a"}, {ID: "b", Title: "Beta", Destination: "/item/b"},
				}}}, nil
			},
		},
		nativeui.Route{
			Path: "/item/{id}",
			Screen: func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Item " + req.Params["id"], Text: "Details for " + req.Params["id"]}, nil
			},
		},
	)
	app, _, _ := newRuntimeApp(t, ui, nil)
	s := startSession(t, app, Options{SplitWidth: 100})
	s.Render(120, 28)
	if !s.Wide() || !strings.Contains(s.ScreenText(), "Select an item") {
		t.Fatalf("wide initial: wide=%v\n%s", s.Wide(), s.ScreenText())
	}
	s.HandleKey(keyCode(input.KeyEnter))
	if wide := s.ScreenText(); !strings.Contains(wide, "Alpha") || !strings.Contains(wide, "Details for a") {
		t.Fatalf("wide master-detail missing panes:\n%s", wide)
	}
	s.Resize(72, 20)
	if s.Wide() || len(s.Frame().Panes) != 1 || !strings.Contains(s.ScreenText(), "Details for a") || !strings.Contains(s.ScreenText(), "Back") {
		t.Fatalf("narrow layout: wide=%v panes=%d\n%s", s.Wide(), len(s.Frame().Panes), s.ScreenText())
	}
	s.Resize(115, 24)
	if len(s.Frame().Panes) != 2 {
		t.Fatalf("wide layout panes = %d, want 2", len(s.Frame().Panes))
	}
	var _ *view.Tree = s.Tree()
}

func TestFormControlsSearchMultiSelectAndAltLeft(t *testing.T) {
	ui := mustUI(t, "/home",
		nativeui.Route{
			Path: "/home",
			Screen: func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
				q := strings.ToLower(req.Values["q"])
				var rows []nativeui.Row
				for _, r := range []nativeui.Row{{ID: "r1", Title: "Alpha", Destination: "/form"}, {ID: "r2", Title: "Beta", Destination: "/form"}, {ID: "r3", Title: "Gamma", Destination: "/form"}} {
					if q == "" || strings.Contains(strings.ToLower(r.Title), q) {
						rows = append(rows, r)
					}
				}
				return nativeui.Screen{
					Title: "Searchable", Values: map[string]string{"q": req.Values["q"]},
					List: &nativeui.List{SearchKey: "q", SearchPlaceholder: "Filter rows", Selection: &nativeui.Selection{Key: "picked", Maximum: 2}, Rows: rows},
				}, nil
			},
		},
		nativeui.Route{
			Path: "/form",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Controls", Form: &nativeui.Form{Fields: []nativeui.Field{
					{Key: "flag", Label: "Flag", Kind: "toggle", Value: "false"},
					{Key: "color", Label: "Color", Kind: "select", Value: "red", Options: []nativeui.Option{{Value: "red", Label: "Red"}, {Value: "gray", Label: "Gray", Disabled: true}, {Value: "blue", Label: "Blue"}}},
					{Key: "gain", Label: "Gain", Kind: "slider", Value: "0", Slider: &nativeui.SliderRange{NumberRange: nativeui.NumberRange{Min: -6, Max: 6}, Step: 3}},
				}}}, nil
			},
		},
	)
	app, _, _ := newRuntimeApp(t, ui, nil)
	s := startSession(t, app, Options{SplitWidth: 120})
	s.Render(80, 24)
	sendKeys(s, keyRune(' '), keyCode(input.KeyDown), keyRune(' '), keyCode(input.KeyDown), keyRune(' '))
	if st, _ := s.Controller().State(0); len(st.Picked) != 2 {
		t.Fatalf("multi-select picked = %v, want 2", st.Picked)
	}
	s.Controller().Search(0, "bet")
	mustErrIf(t, s.PendingTimers() == 0, "expected debounced search timer")
	s.FlushTimers()
	s.Render(80, 24)
	if got := len(s.Frame().Panes[0].List.Rows); got != 1 {
		t.Fatalf("filtered rows = %d, want 1", got)
	}
	s.HandleKey(keyCode(input.KeyEnter))
	if s.Controller().Depth() != 2 {
		t.Fatalf("expected /form at depth 2; got %d", s.Controller().Depth())
	}
	assertField := func(key, want string, keys ...input.Key) {
		t.Helper()
		sendKeys(s, keys...)
		if st, _ := s.Controller().State(1); st.Values[key] != want {
			t.Fatalf("%s = %q, want %q", key, st.Values[key], want)
		}
	}
	assertField("flag", "true", keyRune(' '))
	assertField("color", "blue", keyCode(input.KeyTab), keyCode(input.KeyRight))
	assertField("gain", "3", keyCode(input.KeyTab), keyCode(input.KeyRight))
	assertField("gain", "6", keyCode(input.KeyEnd))
	assertField("gain", "-6", keyCode(input.KeyHome))
	s.HandleKey(input.Key{Code: input.KeyLeft, Mods: input.ModAlt})
	mustErrIf(t, s.asking == nil, "Alt+Left on dirty form should open leave prompt")
	sendKeys(s, keyCode(input.KeyRight), keyCode(input.KeyEnter))
	if s.Controller().Depth() != 1 {
		t.Fatalf("expected Back to return to /home; depth=%d", s.Controller().Depth())
	}
}

func TestTUIComboboxRendersAsChoicePicker(t *testing.T) {
	ui := mustUI(t, "/home", nativeui.Route{
		Path: "/home",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Issue", Form: &nativeui.Form{Fields: []nativeui.Field{{
				Key: "project", Label: "Project", Kind: nativeui.FieldCombobox, Value: "alpha",
				Options: []nativeui.Option{{Value: "alpha", Label: "Alpha Launch"}, {Value: "old", Label: "Old Archive", Disabled: true}, {Value: "beta", Label: "Beta Migration"}},
			}}}}, nil
		},
	})
	app, _, _ := newRuntimeApp(t, ui, nil)
	s := startSession(t, app, Options{})
	s.Render(80, 24)
	if frame := s.ScreenText(); !strings.Contains(frame, "Alpha Launch") {
		t.Fatalf("TUI combobox must display option label:\n%s", frame)
	}
	s.HandleKey(keyCode(input.KeyRight))
	if st, ok := s.Controller().State(0); !ok || st.Values["project"] != "beta" {
		t.Fatalf("TUI combobox value after Right = %q (ok=%v), want beta", st.Values["project"], ok)
	}
	s.Render(80, 24)
	if frame := s.ScreenText(); !strings.Contains(frame, "Beta Migration") {
		t.Fatalf("TUI combobox must render newly selected option label:\n%s", frame)
	}
}

func TestNotesAppTerminalWorkflow(t *testing.T) {
	app := App{Name: "Notes", ID: "com.example.notes.tui.test", Start: notesnative.Start, Stop: notesnative.Stop, Root: notesnative.Root, Command: notesnative.Command}
	s := NewSession(app, Options{SplitWidth: 110})
	s.Start(t.TempDir())
	defer func() {
		if err := s.Shutdown(); err != nil {
			t.Errorf("shutdown: %v", err)
		}
	}()
	s.Render(90, 26)
	if !s.Controller().Started() {
		t.Fatalf("Notes failed to start:\n%s", s.ScreenText())
	}
	screen := s.ScreenText()
	for _, want := range []string{"Notes", "Files", "Settings"} {
		mustErrIf(t, !strings.Contains(screen, want), "Notes root missing %q:\n%s", want, screen)
	}
	s.Controller().Action(0, "new")
	s.Render(90, 26)
	if s.Controller().Depth() != 2 {
		t.Fatalf("expected New note form at depth 2; got %d", s.Controller().Depth())
	}
	s.Controller().Action(1, "save")
	s.Render(90, 26)
	if !strings.Contains(s.ScreenText(), "Required") {
		t.Fatalf("expected inline validation error on empty title:\n%s", s.ScreenText())
	}
	typeText(s, "Field report")
	s.HandleKey(keyCode(input.KeyTab))
	typeText(s, "Line one")
	s.HandleKey(keyCode(input.KeyEnter))
	typeText(s, "Line two")
	s.FlushTimers()
	s.Render(90, 26)
	state, ok := s.Controller().State(1)
	if !ok || state.Values["title"] != "Field report" || !strings.Contains(state.Values["body"], "Line one\nLine two") {
		t.Fatalf("unexpected form values after typing: %+v", state.Values)
	}
	s.HandleKey(keyCode(input.KeyEscape))
	if s.asking == nil {
		t.Fatalf("expected leave prompt on Esc from dirty form:\n%s", s.ScreenText())
	}
	if !strings.Contains(s.ScreenText(), "Keep Editing") {
		t.Fatalf("leave prompt missing Keep Editing:\n%s", s.ScreenText())
	}
	s.HandleKey(keyCode(input.KeyEnter))
	if s.asking != nil || s.Controller().Depth() != 2 {
		t.Fatalf("Keep Editing did not stay on form: asking=%v depth=%d", s.asking, s.Controller().Depth())
	}
	s.Controller().Action(1, "save")
	s.Render(90, 26)
	if s.Controller().Depth() != 1 {
		t.Fatalf("expected return to Notes list after save; depth=%d screen:\n%s", s.Controller().Depth(), s.ScreenText())
	}
	if !strings.Contains(s.ScreenText(), "Field report") {
		t.Fatalf("saved note missing from list:\n%s", s.ScreenText())
	}
	s.HandleKey(keyCode(input.KeyEnter))
	if s.Controller().Depth() != 2 {
		t.Fatalf("Enter on saved note did not open detail; depth=%d", s.Controller().Depth())
	}
	s.Controller().Edit(1, "body", "Line one\nLine two\nDraft line")
	s.FlushTimers()
	s.Render(90, 26)
	s.HandleKey(keyCode(input.KeyEscape))
	mustErrIf(t, s.asking == nil, "expected leave prompt for edited saved note")
	s.HandleKey(keyCode(input.KeyRight))
	s.HandleKey(keyCode(input.KeyEnter))
	if s.Controller().Depth() != 1 {
		t.Fatalf("Keep Draft should return to list; depth=%d", s.Controller().Depth())
	}
	s.HandleKey(keyCode(input.KeyEnter))
	reopened := s.ScreenText()
	state, _ = s.Controller().State(1)
	if !strings.Contains(state.Values["body"], "Draft line") {
		t.Fatalf("reopened note did not recover kept draft: %+v", state.Values)
	}
	mustErrIf(t, !strings.Contains(strings.ToLower(reopened), "draft"), "reopened note missing draft recovery notice:\n%s", reopened)
	s.HandleKey(keyCode(input.KeyEscape))
	s.HandleKey(keyCode(input.KeyRight))
	s.HandleKey(keyCode(input.KeyRight))
	s.HandleKey(keyCode(input.KeyEnter))
	if s.Controller().Depth() != 1 {
		t.Fatalf("Discard should return to list; depth=%d", s.Controller().Depth())
	}
	s.Controller().Action(0, "about")
	s.Render(90, 26)
	mustErrIf(t, s.Frame().Sheet == nil, "expected About Notes sheet to open")
	if !strings.Contains(s.ScreenText(), "About Notes") {
		t.Fatalf("sheet text missing About Notes:\n%s", s.ScreenText())
	}
	s.HandleKey(keyCode(input.KeyEscape))
	mustErrIf(t, s.Frame().Sheet != nil, "Esc did not dismiss About Notes sheet")
	s.Controller().OpenTab(2)
	s.Render(90, 26)
	if !strings.Contains(s.ScreenText(), "Settings") {
		t.Fatalf("Settings tab did not render:\n%s", s.ScreenText())
	}
	s.Resize(124, 30)
	mustErrIf(t, !s.Wide(), "expected wide layout at 124 cols")
	s.Resize(74, 22)
	mustErrIf(t, s.Wide(), "expected narrow layout at 74 cols")
}

func TestGalleryAppTerminalWorkflow(t *testing.T) {
	var copied string
	app := App{
		Name:    "Gallery",
		ID:      "com.example.gallery.tui.test",
		Start:   gallerynative.Start,
		Stop:    gallerynative.Stop,
		Root:    gallerynative.Root,
		Command: gallerynative.Command,
	}
	s := NewSession(app, Options{
		SplitWidth: 110,
		ClipboardWrite: func(text string) bool {
			copied = text
			return true
		},
		ClipboardRead: func() (string, error) { return "host-clip", nil },
	})
	s.Start(t.TempDir())
	defer func() {
		if err := s.Shutdown(); err != nil {
			t.Errorf("shutdown: %v", err)
		}
	}()
	s.Render(92, 28)
	if !s.Controller().Started() {
		t.Fatalf("Gallery failed to start:\n%s", s.ScreenText())
	}
	if !strings.Contains(s.ScreenText(), "Form fields") {
		t.Fatalf("Gallery Controls tab missing Form fields:\n%s", s.ScreenText())
	}
	s.HandleKey(keyCode(input.KeyEnter))
	if s.Controller().Depth() != 2 {
		t.Fatalf("expected Form fields at depth 2; got %d", s.Controller().Depth())
	}
	s.Controller().Edit(1, "name", "Terminal Gallery")
	s.Controller().Edit(1, "subscribe", "true")
	s.Controller().Action(1, "save")
	s.Render(92, 28)
	if !strings.Contains(s.ScreenText(), "Saved") && !strings.Contains(s.Frame().Status, "Saved") {
		t.Fatalf("expected save status; frame status=%q\n%s", s.Frame().Status, s.ScreenText())
	}
	s.HandleKey(keyCode(input.KeyEscape))
	if s.Controller().Depth() != 1 {
		t.Fatalf("Esc did not return from Form fields; depth=%d", s.Controller().Depth())
	}
	openRowByTitle := func(title string) {
		t.Helper()
		frame := s.Frame()
		mustErrIf(t, len(frame.Panes) == 0 || frame.Panes[0].List == nil, "no list on screen while looking for %q", title)
		for i, row := range frame.Panes[0].List.Rows {
			if row.Title == title {
				s.Controller().OpenRow(frame.Panes[0].Level, i)
				s.Render(92, 28)
				return
			}
		}
		t.Fatalf("row %q not found in list", title)
	}
	openRowByTitle("Slider")
	if !strings.Contains(s.ScreenText(), "●") {
		t.Fatalf("Slider screen missing slider thumb:\n%s", s.ScreenText())
	}
	s.HandleKey(keyCode(input.KeyEscape))
	openRowByTitle("Sortable table")
	frame := s.Frame()
	mustErrIf(t, len(frame.Panes) == 0 || frame.Panes[0].Table == nil, "expected table on Sortable table screen")
	tablePane := frame.Panes[0]
	s.Controller().SortTable(tablePane.Level, tablePane.Key, tablePane.Table.Columns[0].ID)
	s.Render(92, 28)
	if !strings.Contains(s.ScreenText(), "▲") {
		t.Fatalf("sorted table missing sort indicator:\n%s", s.ScreenText())
	}
	s.HandleKey(keyCode(input.KeyEscape))
	openRowByTitle("Secure text field")
	typeText(s, "hunter2")
	if strings.Contains(s.ScreenText(), "hunter2") {
		t.Fatalf("Gallery secure text leaked plaintext:\n%s", s.ScreenText())
	}
	if !strings.Contains(s.ScreenText(), "•••••••") {
		t.Fatalf("Gallery secure text missing mask:\n%s", s.ScreenText())
	}
	s.HandleKey(keyCode(input.KeyEscape))
	s.Controller().OpenTab(1)
	s.Render(92, 28)
	openRowByTitle("Search, filter and page")
	mustErrIf(t, s.Frame().Panes[0].List == nil || s.Frame().Panes[0].List.More == "", "expected Load More on browse list")
	beforeRows := len(s.Frame().Panes[0].List.Rows)
	s.Controller().LoadMore(1)
	s.Render(92, 28)
	if afterRows := len(s.Frame().Panes[0].List.Rows); afterRows <= beforeRows {
		t.Fatalf("Load More did not grow rows: before=%d after=%d", beforeRows, afterRows)
	}
	s.HandleKey(keyCode(input.KeyEscape))
	openRowByTitle("Sectioned list")
	if !strings.Contains(s.ScreenText(), "──") {
		t.Fatalf("Sectioned list missing section headers:\n%s", s.ScreenText())
	}
	s.HandleKey(keyCode(input.KeyEscape))
	s.Controller().OpenTab(2)
	s.Render(92, 28)
	openRowByTitle("Multiple selection")
	s.Controller().Action(1, s.Frame().Panes[0].Default())
	s.Render(92, 28)
	if s.presenting == nil {
		t.Fatalf("expected Multiple selection presentation modal:\n%s", s.ScreenText())
	}
	if !strings.Contains(s.ScreenText(), "[ ]") && !strings.Contains(s.ScreenText(), "[x]") {
		t.Fatalf("Multiple selection modal missing checkboxes:\n%s", s.ScreenText())
	}
	s.HandleKey(keyCode(input.KeyEscape))
	mustErrIf(t, s.presenting != nil, "Esc did not cancel dismissible presentation modal")
	s.HandleKey(keyCode(input.KeyEscape))
	openRowByTitle("Effects")
	openRowByTitle("Sheet and dismiss")
	s.Controller().Action(2, s.Frame().Panes[0].Default())
	s.Render(92, 28)
	mustErrIf(t, s.Frame().Sheet == nil, "expected Sheet and dismiss modal sheet")
	s.HandleKey(keyCode(input.KeyEscape))
	mustErrIf(t, s.Frame().Sheet != nil, "Esc did not dismiss Gallery sheet")
	s.HandleKey(keyCode(input.KeyEscape))
	s.HandleKey(keyCode(input.KeyEscape))
	s.Controller().OpenTab(3)
	s.Render(92, 28)
	openRowByTitle("Capability matrix")
	for _, want := range []string{"Renderer & Protocol", "tui", "Status Summary", "UI & Controls"} {
		if !strings.Contains(s.ScreenText(), want) {
			t.Fatalf("matrix missing %q:\n%s", want, s.ScreenText())
		}
	}
	s.Controller().Query(1, "q", "privacy/v1")
	s.Render(92, 28)
	if !strings.Contains(s.ScreenText(), "Privacy  Not advertised") {
		t.Fatalf("matrix search:\n%s", s.ScreenText())
	}
	s.Controller().Back()
	s.Render(92, 28)
	openRowByTitle("Clipboard")
	s.Controller().Action(1, "copy")
	s.Render(92, 28)
	if copied != "Copied from the GoFastr gallery." {
		t.Fatalf("Gallery Clipboard copy = %q, want gallery sentence; status=%q", copied, s.Frame().Status)
	}
	s.Controller().Action(1, "read")
	s.Render(92, 28)
	if !strings.Contains(s.Frame().Status, "9") && !strings.Contains(s.ScreenText(), "9") {
		t.Fatalf("Gallery Clipboard read did not report 9 UTF-8 bytes of host-clip; status=%q\n%s", s.Frame().Status, s.ScreenText())
	}
	s.HandleKey(keyCode(input.KeyEscape))
	openRowByTitle("Protected screen")
	if len(s.alerts) == 0 {
		t.Fatalf("expected refusal alert for unsupported privacy/v1 screen; depth=%d", s.Controller().Depth())
	}
	s.HandleKey(keyCode(input.KeyEnter))
	mustErrIf(t, len(s.alerts) != 0, "Enter did not dismiss refusal alert")
}

func TestSharedScreenContract(t *testing.T) { renderertest.Check(t, renderer) }

func TestGalleryListReorder(t *testing.T) {
	ui, err := gallery.New()
	mustErr(t, err)
	app, _, _ := newRuntimeApp(t, ui, nil)
	app.Root = ui.Root
	s := startSession(t, app, Options{})
	s.Render(80, 24)
	c := s.Controller()
	c.OpenTab(1)
	pane := c.Frame(false).Panes[0]
	for i, row := range pane.List.Rows {
		if row.ID == "reorder" {
			c.OpenRow(pane.Level, i)
			break
		}
	}
	s.Render(80, 24)
	if !strings.Contains(s.ScreenText(), "Move row") {
		t.Fatal(s.ScreenText())
	}
	move := func(code input.KeyCode) { s.HandleKey(input.Key{Code: code, Mods: input.ModAlt}) }
	check := func(index int, want string) {
		t.Helper()
		list := s.Frame().Panes[0].List
		if list == nil || list.Selected != index || list.Rows[index].ID != want {
			t.Fatalf("expected %s at %d, got %+v\n%s", want, index, list, s.ScreenText())
		}
	}
	s.HandleKey(keyCode(input.KeyDown))
	check(1, "pack")
	move(input.KeyUp)
	check(0, "pack")
	move(input.KeyUp)
	check(0, "pack")
	move(input.KeyDown)
	move(input.KeyDown)
	check(2, "pack")
	move(input.KeyDown)
	check(2, "pack")
	s.HandleKey(keyCode(input.KeyDown))
	move(input.KeyUp)
	check(3, "archived")
}

func TestProtocolBridgeAdaptsHandleOnlyApp(t *testing.T) {
	ui := mustUI(t, "/home", nativeui.Route{
		Path: "/home",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Home", Text: "Welcome"}, nil
		},
	})
	var rt *nativeui.Runtime
	var seen []string
	app := App{
		Name: "HandleOnly",
		Start: func(string) error {
			var err error
			rt, err = nativeui.NewRuntime(ui, nativeui.RuntimeOptions{})
			return err
		},
		Root: func() string { return "/home" },
		Stop: func() error { rt = nil; return nil },
		Handle: func(ctx context.Context, cmd nativeui.Command) nativeui.Reply {
			seen = append(seen, cmd.Kind)
			return rt.Handle(ctx, cmd)
		},
	}
	s := NewSession(app, Options{})
	s.Start(t.TempDir())
	s.Render(80, 24)
	if !strings.Contains(s.ScreenText(), "Welcome") {
		t.Fatalf("expected rendered Home screen, got:\n%s", s.ScreenText())
	}
	if err := s.Shutdown(); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if len(seen) < 3 || seen[0] != "hello" || seen[1] != "open" || seen[len(seen)-1] != "disconnect" {
		t.Fatalf("unexpected commands: %v", seen)
	}
}
