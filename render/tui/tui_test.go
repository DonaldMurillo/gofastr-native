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
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/tui/input"
	"github.com/DonaldMurillo/gofastr-native/tui/view"
)

func keyRune(r rune) input.Key          { return input.Key{Code: input.KeyRune, Rune: r} }
func keyCode(c input.KeyCode) input.Key { return input.Key{Code: c} }

func typeText(s *Session, text string) {
	for _, r := range text {
		s.HandleKey(keyRune(r))
	}
}

func newRuntimeApp(t *testing.T, ui *nativeui.App, drafts behavior.DraftStore) (App, *nativeui.Runtime, *[]string) {
	t.Helper()
	var rt *nativeui.Runtime
	var seenKinds []string
	app := App{
		Name: "Fixture",
		ID:   "com.example.fixture",
		Start: func(dataDir string) error {
			var err error
			rt, err = nativeui.NewRuntime(ui, nativeui.RuntimeOptions{Drafts: drafts})
			return err
		},
		Stop: func() error {
			rt = nil
			return nil
		},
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

func TestHelloNegotiationAndCapabilityAdvertisement(t *testing.T) {
	ui, err := nativeui.New("/home", nativeui.Route{
		Path: "/home",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Home", Text: "Welcome"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	t.Run("default omits clipboard", func(t *testing.T) {
		drafts, err := behavior.NewFileDraftStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		app, _, seen := newRuntimeApp(t, ui, drafts)
		s := NewSession(app, Options{})
		s.Start(t.TempDir())
		s.Render(80, 24)

		contract, ok := s.Contract()
		if !ok {
			t.Fatal("expected negotiated contract")
		}
		if contract.Renderer != RendererName {
			t.Fatalf("renderer = %q, want %q", contract.Renderer, RendererName)
		}
		for _, capName := range []nativeui.Capability{
			nativeui.CapabilityNavigation,
			nativeui.CapabilityEditor,
			nativeui.CapabilityDrafts,
			nativeui.CapabilitySheets,
			nativeui.CapabilityAnnouncement,
			nativeui.CapabilityPresentation,
			nativeui.CapabilityTable,
			nativeui.CapabilityNumberField,
			nativeui.CapabilitySecureTextField,
			nativeui.CapabilitySlider,
			nativeui.CapabilityProgress,
		} {
			if contract.Capabilities[capName] != nativeui.SupportAvailable {
				t.Errorf("capability %s = %q, want available", capName, contract.Capabilities[capName])
			}
		}
		if contract.Capabilities[nativeui.CapabilityClipboard] == nativeui.SupportAvailable {
			t.Fatal("clipboard/v1 must not be advertised without clipboard callbacks")
		}
		if err := s.Shutdown(); err != nil {
			t.Fatalf("shutdown: %v", err)
		}
		if !slices.Contains(*seen, "disconnect") {
			t.Fatalf("expected clean disconnect command on shutdown; saw %v", *seen)
		}
	})

	t.Run("explicit clipboard callbacks advertise operations", func(t *testing.T) {
		app, _, _ := newRuntimeApp(t, ui, nil)
		s := NewSession(app, Options{
			ClipboardWrite: func(string) bool { return true },
			ClipboardRead:  func() (string, error) { return "hello", nil },
		})
		s.Start(t.TempDir())
		defer s.Shutdown()

		contract, ok := s.Contract()
		if !ok {
			t.Fatal("expected negotiated contract")
		}
		if contract.Capabilities[nativeui.CapabilityClipboard] != nativeui.SupportAvailable {
			t.Fatal("clipboard/v1 should be available when callbacks are configured")
		}
		if contract.OperationSupport(nativeui.CapabilityClipboard, sharing.ClipboardWrite) != nativeui.SupportAvailable ||
			contract.OperationSupport(nativeui.CapabilityClipboard, sharing.ClipboardRead) != nativeui.SupportAvailable {
			t.Fatalf("unexpected clipboard operations: %+v", contract.Operations)
		}
	})
}

func TestLegacyHelloDowngrade(t *testing.T) {
	ui, err := nativeui.New("/home", nativeui.Route{
		Path: "/home",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Legacy Home", Text: "Connected"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	t.Run("rejects operations then rejects extended caps", func(t *testing.T) {
		drafts, err := behavior.NewFileDraftStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		base, _, _ := newRuntimeApp(t, ui, drafts)
		rawCmd := base.Command
		base.Command = func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err == nil && cmd.Kind == "hello" && cmd.Hello != nil {
				if len(cmd.Hello.Operations) > 0 {
					reply := nativeui.Reply{Version: nativeui.ProtocolVersion, Error: &nativeui.ActionError{Code: "protocol", Message: "nativeui: unknown operations field"}}
					b, _ := json.Marshal(reply)
					return string(b), nil
				}
				if _, hasTable := cmd.Hello.Capabilities[nativeui.CapabilityTable]; hasTable {
					reply := nativeui.Reply{Version: nativeui.ProtocolVersion, Error: &nativeui.ActionError{Code: "protocol", Message: "nativeui: invalid capability \"table/v1\""}}
					b, _ := json.Marshal(reply)
					return string(b), nil
				}
			}
			return rawCmd(payload)
		}

		s := NewSession(base, Options{
			ClipboardWrite: func(string) bool { return true },
		})
		s.Start(t.TempDir())
		defer s.Shutdown()
		s.Render(80, 24)

		if !s.Controller().Started() {
			t.Fatal("expected legacy hello downgrade to succeed")
		}
		if s.HelloAttempts() != 3 {
			t.Fatalf("hello attempts = %d, want 3 (full -> no-ops -> core)", s.HelloAttempts())
		}
		contract, ok := s.Contract()
		if !ok {
			t.Fatal("missing negotiated contract")
		}
		if contract.Capabilities[nativeui.CapabilityClipboard] == nativeui.SupportAvailable {
			t.Fatal("downgraded hello must not advertise clipboard/v1 without operations")
		}
		if _, hasTable := contract.Capabilities[nativeui.CapabilityTable]; hasTable {
			t.Fatal("downgraded hello must not retain rejected table/v1")
		}
		if contract.Capabilities[nativeui.CapabilityDrafts] != nativeui.SupportAvailable {
			t.Fatal("downgraded core hello should retain drafts/v1")
		}
		if !strings.Contains(s.ScreenText(), "Legacy Home") {
			t.Fatalf("screen missing Legacy Home:\n%s", s.ScreenText())
		}
	})

	t.Run("incompatible protocol version does not silently downgrade", func(t *testing.T) {
		base, _, _ := newRuntimeApp(t, ui, nil)
		base.Command = func(payload string) (string, error) {
			reply := nativeui.Reply{Version: nativeui.ProtocolVersion, Error: &nativeui.ActionError{Code: "protocol", Message: "nativeui: incompatible mobile protocol"}}
			b, _ := json.Marshal(reply)
			return string(b), nil
		}
		s := NewSession(base, Options{})
		s.Start(t.TempDir())
		defer s.Shutdown()
		if s.Controller().Started() {
			t.Fatal("incompatible protocol version must fail startup")
		}
		if s.HelloAttempts() != 1 {
			t.Fatalf("incompatible version should not retry downgrade; attempts = %d", s.HelloAttempts())
		}
	})
}

func TestPreTUIRuntimeRequiresRebuild(t *testing.T) {
	var commands []string
	app := App{
		Start: func(string) error { return nil },
		Stop:  func() error { return nil },
		Root:  func() string { return "/home" },
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
				return "", err
			}
			commands = append(commands, cmd.Kind)
			if cmd.Kind != "hello" || cmd.Hello == nil || cmd.Hello.Renderer != "tui" {
				t.Fatalf("unexpected command to legacy runtime: %s", payload)
			}
			// The version 1 runtime returned this reply before it recognized tui.
			return `{"version":1,"revision":0,"error":{"code":"protocol","message":"nativeui: unknown renderer"},"changed":false}`, nil
		},
	}
	s := NewSession(app, Options{})
	s.Start(t.TempDir())
	defer s.Shutdown()
	if s.Controller().Started() || s.HelloAttempts() != 1 || !slices.Equal(commands, []string{"hello"}) {
		t.Fatalf("started = %v, hello attempts = %d, commands = %v", s.Controller().Started(), s.HelloAttempts(), commands)
	}
	if len(s.alerts) != 1 || !strings.Contains(s.alerts[0], "Rebuild the app with a nativeui runtime that supports tui.") {
		t.Fatalf("missing upgrade instruction: %v", s.alerts)
	}
}

func TestClipboardCallbacksOSC52BackgroundAndUnsupportedService(t *testing.T) {
	var copied string
	var readVal string
	var readOutcome nativeui.ServiceResult
	var writeOutcome nativeui.ServiceResult
	var unsupportedOutcome nativeui.ServiceResult
	var osc52Seq string

	ui, err := nativeui.New("/home", nativeui.Route{
		Path: "/home",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Services",
				Text:  "Clipboard and service tests",
				Actions: []nativeui.Action{
					{ID: "copy", Label: "Copy", Primary: true},
					{ID: "paste", Label: "Paste"},
					{ID: "share", Label: "Share"},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"copy": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{
					ID:        "clip-write",
					Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWrite, Text: "terminal-secret"},
				}}, nil
			},
			"paste": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{
					ID:        "clip-read",
					Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardRead},
				}}, nil
			},
			"share": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{
					ID:    "share-text",
					Share: &sharing.Request{Title: "Hi", Text: "Body"},
				}}, nil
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
	if err != nil {
		t.Fatal(err)
	}

	// Verify EncodeOSC52 validation and encoding.
	seq, err := EncodeOSC52("hello")
	if err != nil {
		t.Fatalf("EncodeOSC52: %v", err)
	}
	wantSeq := "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte("hello")) + "\x07"
	if seq != wantSeq {
		t.Fatalf("EncodeOSC52 = %q, want %q", seq, wantSeq)
	}
	if _, err := EncodeOSC52(strings.Repeat("a", MaxOSC52Bytes+1)); err == nil {
		t.Fatal("oversized OSC 52 payload was accepted")
	}
	if _, err := EncodeOSC52("bad\x00nul"); err == nil {
		t.Fatal("NUL byte in OSC 52 payload was accepted")
	}

	// Test OSC 52 write + foreground read + background refusal.
	app, _, _ := newRuntimeApp(t, ui, nil)
	s := NewSession(app, Options{
		OSC52Write: func(sequence string) bool {
			osc52Seq = sequence
			copied = "ok"
			return true
		},
		ClipboardRead: func() (string, error) { return "from-host", nil },
	})
	s.Start(t.TempDir())
	defer s.Shutdown()
	s.Render(80, 24)

	s.Controller().Action(0, "copy")
	s.Render(80, 24)
	if copied != "ok" || writeOutcome.Status != nativeui.EffectCompleted {
		t.Fatalf("foreground OSC 52 copy failed: copied=%q outcome=%+v", copied, writeOutcome)
	}
	if !strings.HasPrefix(osc52Seq, "\x1b]52;c;") || !strings.HasSuffix(osc52Seq, "\x07") {
		t.Fatalf("unexpected OSC 52 sequence: %q", osc52Seq)
	}

	s.Controller().Action(0, "paste")
	s.Render(80, 24)
	if readOutcome.Status != nativeui.EffectCompleted || readVal != "from-host" {
		t.Fatalf("foreground clipboard read failed: outcome=%+v val=%q", readOutcome, readVal)
	}

	// Simulate losing terminal focus (background): both read and write must refuse.
	s.HandleEvent(input.Focus{Focused: false})
	if s.Focused() {
		t.Fatal("expected unfocused state")
	}
	readOutcome, writeOutcome = nativeui.ServiceResult{}, nativeui.ServiceResult{}
	s.Controller().Action(0, "paste")
	if readOutcome.Status != nativeui.EffectDenied {
		t.Fatalf("background clipboard read status = %q, want denied", readOutcome.Status)
	}
	s.Controller().Action(0, "copy")
	if writeOutcome.Status != nativeui.EffectFailed {
		t.Fatalf("background clipboard write status = %q, want failed", writeOutcome.Status)
	}

	// Unsupported service (sharing/v1 is not advertised): settles cleanly as unsupported.
	s.HandleEvent(input.Focus{Focused: true})
	s.Controller().Action(0, "share")
	s.Render(80, 24)
	if unsupportedOutcome.Status != nativeui.EffectUnsupported {
		t.Fatalf("unsupported sharing service status = %q, want %q (outcome=%+v)", unsupportedOutcome.Status, nativeui.EffectUnsupported, unsupportedOutcome)
	}
	if !strings.Contains(s.Frame().Status, "unsupported") {
		t.Fatalf("expected settled unsupported status; got %q", s.Frame().Status)
	}

	// Direct DesktopServices unsupported settlement guard.
	var directOutcome nativeui.ServiceResult
	svc := s.DesktopServices()
	if svc.ShareText != nil {
		t.Fatal("ShareText must be nil when unconfigured")
	}
	// Verify no-clipboard session settles clipboard write/read as unsupported.
	app2, _, _ := newRuntimeApp(t, ui, nil)
	s2 := NewSession(app2, Options{})
	s2.Start(t.TempDir())
	defer s2.Shutdown()
	if s2.DesktopServices().WriteClipboard != nil || s2.DesktopServices().ReadClipboard != nil {
		t.Fatal("unconfigured session must not expose clipboard handlers")
	}
	_ = directOutcome
}

func TestFocusOrderDisabledRowRefusalAndBusyGating(t *testing.T) {
	actionCount := 0
	ui, err := nativeui.New("/home",
		nativeui.Route{
			Path: "/home",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title:   "Items",
					Actions: []nativeui.Action{{ID: "ping", Label: "Ping", Primary: true}},
					List: &nativeui.List{
						Rows: []nativeui.Row{
							{ID: "disabled", Title: "Locked Row", Destination: "/detail", Disabled: true},
							{ID: "enabled", Title: "Open Row", Destination: "/detail"},
						},
					},
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"ping": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					actionCount++
					return nativeui.Result{Announcement: "Pong"}, nil
				},
			},
		},
		nativeui.Route{
			Path: "/detail",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: "Detail",
					Form: &nativeui.Form{
						Fields: []nativeui.Field{
							{Key: "locked", Label: "Locked", Kind: "text", Value: "immutable", Disabled: true},
							{Key: "name", Label: "Name", Kind: "text", Required: true},
							{Key: "secret", Label: "PIN", Kind: nativeui.FieldSecureText},
						},
					},
					Actions: []nativeui.Action{{ID: "save", Label: "Save", Primary: true, Commit: true}},
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"save": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
					actionCount++
					if req.Values["name"] == "" {
						return nativeui.Result{}, &nativeui.ActionError{
							Code:    "validation",
							Message: "Fix the highlighted fields.",
							Fields:  map[string]string{"name": "Required."},
						}
					}
					return nativeui.Result{Announcement: "Saved " + req.Values["name"]}, nil
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	// Queue runner to test busy gating deterministically.
	var queued []func()
	holdQueue := false
	app, _, _ := newRuntimeApp(t, ui, nil)
	s := newSession(app, Options{SplitWidth: 120}, sessionHooks{
		run: func(work func() func()) {
			if holdQueue {
				queued = append(queued, func() {
					if done := work(); done != nil {
						done()
					}
				})
				return
			}
			if done := work(); done != nil {
				done()
			}
		},
	})
	s.Start(t.TempDir())
	defer s.Shutdown()
	s.Render(80, 24) // narrow single-pane

	// Row 0 is disabled: pressing Enter MUST NOT navigate.
	s.HandleKey(keyCode(input.KeyEnter))
	if s.Controller().Depth() != 1 {
		t.Fatalf("Enter on disabled row navigated (depth=%d)", s.Controller().Depth())
	}
	if !strings.Contains(s.ScreenText(), "[disabled]") {
		t.Fatalf("disabled row should be marked in output:\n%s", s.ScreenText())
	}

	// Busy gating: hold backend queue, trigger Ping, verify Busy() == true and
	// additional actions/navigation/quit are gated while in flight.
	holdQueue = true
	s.Controller().Action(0, "ping")
	s.Render(80, 24)
	if !s.Controller().Busy() {
		t.Fatal("expected controller to be busy while command is in flight")
	}
	if !strings.Contains(s.ScreenText(), "[busy]") {
		t.Fatalf("expected [busy] indicator in status bar:\n%s", s.ScreenText())
	}
	// Attempting second action, row open, or quit while busy must not run.
	s.Controller().Action(0, "ping")
	s.HandleKey(keyRune('q'))
	if s.QuitRequested() {
		t.Fatal("q must be gated while busy")
	}
	holdQueue = false
	for len(queued) > 0 {
		fn := queued[0]
		queued = queued[1:]
		fn()
	}
	s.Render(80, 24)
	if actionCount != 1 {
		t.Fatalf("busy gate allowed duplicate action: count=%d, want 1", actionCount)
	}
	if !strings.Contains(s.ScreenText(), "Pong") {
		t.Fatalf("expected Pong announcement:\n%s", s.ScreenText())
	}

	// Down to row 1 (enabled), Enter opens /detail.
	s.HandleKey(keyCode(input.KeyDown))
	s.HandleKey(keyCode(input.KeyEnter))
	if s.Controller().Depth() != 2 {
		t.Fatalf("expected navigation to /detail; depth=%d", s.Controller().Depth())
	}

	// Focus order guard: disabled field "locked" is skipped; auto-focus lands on "name".
	focused := s.Tree().Focused()
	if focused == nil || focused.Key() != "fld-"+s.Frame().Panes[0].Key+"-name" {
		key := ""
		if focused != nil {
			key = focused.Key()
		}
		t.Fatalf("initial form focus = %q, want name field (skipping disabled locked field)", key)
	}

	// Tab moves to secure PIN field; typing must NEVER leak plaintext into ScreenText().
	s.HandleKey(keyCode(input.KeyTab))
	typeText(s, "9876")
	screen := s.ScreenText()
	if strings.Contains(screen, "9876") {
		t.Fatalf("secure text field leaked plaintext to terminal cells:\n%s", screen)
	}
	if !strings.Contains(screen, "••••") {
		t.Fatalf("secure text field should display masked bullets:\n%s", screen)
	}

	// Shift+Tab cycles cleanly back to "name" (never focusing disabled "locked").
	s.HandleKey(input.Key{Code: input.KeyTab, Mods: input.ModShift})
	if got := s.Tree().Focused().Key(); !strings.HasSuffix(got, "-name") {
		t.Fatalf("Shift+Tab focus = %q, want name field", got)
	}

	// Verify disabled field is never visited across full Tab cycle.
	seenKeys := map[string]bool{}
	for i := 0; i < 10; i++ {
		if f := s.Tree().Focused(); f != nil {
			seenKeys[f.Key()] = true
		}
		s.HandleKey(keyCode(input.KeyTab))
	}
	for k := range seenKeys {
		if strings.HasSuffix(k, "-locked") {
			t.Fatalf("Tab cycle focused disabled field %q", k)
		}
	}
}

func TestDestructivePresentationAndDirtyQuitGuards(t *testing.T) {
	chosen := ""
	ui, err := nativeui.New("/home", nativeui.Route{
		Path: "/home",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Editor",
				Form: &nativeui.Form{
					Fields: []nativeui.Field{{Key: "title", Label: "Title", Kind: "text"}},
					Draft:  &nativeui.Draft{Title: "Keep your draft?", KeepEditing: "Keep Editing", KeepDraft: "Keep Draft", Discard: "Discard"},
				},
				Actions: []nativeui.Action{
					{ID: "erase", Label: "Erase"},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"erase": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Presentation: &nativeui.Presentation{
					ID:          "confirm-erase",
					Kind:        nativeui.PresentationAlert,
					Title:       "Erase all data?",
					Message:     "This cannot be undone.",
					Dismissible: false,
					Choices: []nativeui.PresentationChoice{
						{ID: "wipe", Label: "Erase Now", Role: "destructive"},
						{ID: "purge", Label: "Purge", Role: "destructive"},
					},
				}}, nil
			},
		},
		Presentations: map[string]nativeui.Respond{
			"confirm-erase": func(_ context.Context, _ nativeui.Request, resp nativeui.PresentationResult) (nativeui.Result, error) {
				chosen = resp.Choice
				return nativeui.Result{Announcement: "Erased via " + resp.Choice}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	app, _, seen := newRuntimeApp(t, ui, nil)
	s := NewSession(app, Options{})
	s.Start(t.TempDir())
	s.Render(80, 24)

	// Open non-cancellable destructive presentation.
	s.Controller().Action(0, "erase")
	s.Render(80, 24)
	if s.presenting == nil {
		t.Fatal("expected presentation modal")
	}
	// Esc MUST NOT dismiss a non-cancellable presentation.
	s.HandleKey(keyCode(input.KeyEscape))
	if s.presenting == nil {
		t.Fatal("Esc dismissed a non-cancellable presentation")
	}
	// Verify Enter immediately does NOT trigger a destructive button!
	s.HandleKey(keyCode(input.KeyEnter))
	if chosen != "" || s.presenting == nil {
		t.Fatalf("Enter without explicit navigation activated destructive button: chosen=%q", chosen)
	}
	// Explicitly focus Erase Now via Tab and press Enter.
	s.HandleKey(keyCode(input.KeyTab))
	s.HandleKey(keyCode(input.KeyEnter))
	if chosen != "wipe" || s.presenting != nil {
		t.Fatalf("expected destructive choice wipe after explicit focus; chosen=%q presenting=%v", chosen, s.presenting)
	}

	// Dirty form quit guard: edit field, press Ctrl+C -> opens LeavePrompt.
	s.Controller().Edit(0, "title", "Unsaved work")
	s.Render(80, 24)
	s.HandleKey(input.Key{Code: input.KeyRune, Rune: 'c', Mods: input.ModCtrl})
	if s.asking == nil {
		t.Fatal("Ctrl+C on dirty form must open leave prompt")
	}
	if s.QuitRequested() {
		t.Fatal("Ctrl+C on dirty form must not quit before user answers leave prompt")
	}
	// Default button is Keep Editing: Enter cancels quit.
	s.HandleKey(keyCode(input.KeyEnter))
	if s.asking != nil || s.QuitRequested() {
		t.Fatalf("Keep Editing should stay open: asking=%v quit=%v", s.asking, s.QuitRequested())
	}

	// Press Ctrl+C again, move Right twice to Discard, press Enter -> quits cleanly.
	s.HandleKey(input.Key{Code: input.KeyRune, Rune: 'c', Mods: input.ModCtrl})
	if s.asking == nil {
		t.Fatal("second Ctrl+C on dirty form must open leave prompt")
	}
	s.HandleKey(keyCode(input.KeyRight)) // Keep Draft
	s.HandleKey(keyCode(input.KeyRight)) // Discard
	s.HandleKey(keyCode(input.KeyEnter))
	if !s.QuitRequested() {
		t.Fatal("choosing Discard should allow clean quit")
	}
	if err := s.Shutdown(); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	if !slices.Contains(*seen, "disconnect") {
		t.Fatalf("expected disconnect command on shutdown; saw %v", *seen)
	}
}

func TestResizeRelayoutWideAndNarrow(t *testing.T) {
	ui, err := nativeui.New("/home",
		nativeui.Route{
			Path: "/home",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: "Catalog",
					List: &nativeui.List{
						Rows: []nativeui.Row{
							{ID: "a", Title: "Alpha", Destination: "/item/a"},
							{ID: "b", Title: "Beta", Destination: "/item/b"},
						},
					},
				}, nil
			},
		},
		nativeui.Route{
			Path: "/item/{id}",
			Screen: func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: "Item " + req.Params["id"],
					Text:  "Details for " + req.Params["id"],
				}, nil
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	app, _, _ := newRuntimeApp(t, ui, nil)
	s := NewSession(app, Options{SplitWidth: 100})
	s.Start(t.TempDir())
	defer s.Shutdown()

	// Start wide: master-detail with placeholder.
	s.Render(120, 28)
	if !s.Wide() {
		t.Fatal("expected wide layout at 120 cols")
	}
	if !strings.Contains(s.ScreenText(), "Select an item") {
		t.Fatalf("wide list should show placeholder:\n%s", s.ScreenText())
	}

	// Open Alpha: wide shows both list and detail side by side.
	s.HandleKey(keyCode(input.KeyEnter))
	wideText := s.ScreenText()
	if !strings.Contains(wideText, "Alpha") || !strings.Contains(wideText, "Details for a") {
		t.Fatalf("wide master-detail missing panes:\n%s", wideText)
	}

	// Resize narrow: single-pane detail with Back button.
	s.Resize(72, 20)
	if s.Wide() {
		t.Fatal("expected narrow layout at 72 cols")
	}
	narrowText := s.ScreenText()
	if !strings.Contains(narrowText, "Details for a") || !strings.Contains(narrowText, "Back") {
		t.Fatalf("narrow detail should show Back and details:\n%s", narrowText)
	}
	if len(s.Frame().Panes) != 1 {
		t.Fatalf("narrow layout panes = %d, want 1", len(s.Frame().Panes))
	}

	// Resize back wide: master-detail returns cleanly with both panes.
	s.Resize(115, 24)
	if len(s.Frame().Panes) != 2 {
		t.Fatalf("wide layout panes = %d, want 2", len(s.Frame().Panes))
	}
	var _ *view.Tree = s.Tree()
}

func TestFormControlsSearchMultiSelectAndAltLeft(t *testing.T) {
	ui, err := nativeui.New("/home",
		nativeui.Route{
			Path: "/home",
			Screen: func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
				q := strings.ToLower(req.Values["q"])
				all := []nativeui.Row{
					{ID: "r1", Title: "Alpha", Destination: "/form"},
					{ID: "r2", Title: "Beta", Destination: "/form"},
					{ID: "r3", Title: "Gamma", Destination: "/form"},
				}
				var rows []nativeui.Row
				for _, r := range all {
					if q == "" || strings.Contains(strings.ToLower(r.Title), q) {
						rows = append(rows, r)
					}
				}
				return nativeui.Screen{
					Title:  "Searchable",
					Values: map[string]string{"q": req.Values["q"]},
					List: &nativeui.List{
						SearchKey:         "q",
						SearchPlaceholder: "Filter rows",
						Selection:         &nativeui.Selection{Key: "picked", Maximum: 2},
						Rows:              rows,
					},
				}, nil
			},
		},
		nativeui.Route{
			Path: "/form",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: "Controls",
					Form: &nativeui.Form{
						Fields: []nativeui.Field{
							{Key: "flag", Label: "Flag", Kind: "toggle", Value: "false"},
							{Key: "color", Label: "Color", Kind: "select", Value: "red", Options: []nativeui.Option{
								{Value: "red", Label: "Red"},
								{Value: "gray", Label: "Gray", Disabled: true},
								{Value: "blue", Label: "Blue"},
							}},
							{Key: "gain", Label: "Gain", Kind: "slider", Value: "0", Slider: &nativeui.SliderRange{
								NumberRange: nativeui.NumberRange{Min: -6, Max: 6},
								Step:        3,
							}},
						},
					},
				}, nil
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	app, _, _ := newRuntimeApp(t, ui, nil)
	s := NewSession(app, Options{SplitWidth: 120})
	s.Start(t.TempDir())
	defer s.Shutdown()
	s.Render(80, 24)

	// Multi-select via Space: pick Alpha and Beta, third pick (Gamma) refused by Maximum=2.
	s.HandleKey(keyRune(' '))
	s.HandleKey(keyCode(input.KeyDown))
	s.HandleKey(keyRune(' '))
	s.HandleKey(keyCode(input.KeyDown))
	s.HandleKey(keyRune(' '))
	st, _ := s.Controller().State(0)
	if len(st.Picked) != 2 {
		t.Fatalf("multi-select picked = %v, want 2 (maximum guard)", st.Picked)
	}

	// Search debounce + FlushTimers filters the list.
	s.Controller().Search(0, "bet")
	if s.PendingTimers() == 0 {
		t.Fatal("expected debounced search timer")
	}
	s.FlushTimers()
	s.Render(80, 24)
	if got := len(s.Frame().Panes[0].List.Rows); got != 1 {
		t.Fatalf("filtered rows = %d, want 1", got)
	}

	// Enter opens /form (controls).
	s.HandleKey(keyCode(input.KeyEnter))
	if s.Controller().Depth() != 2 {
		t.Fatalf("expected /form at depth 2; got %d", s.Controller().Depth())
	}

	// Toggle (auto-focused first enabled field): Space toggles false -> true.
	s.HandleKey(keyRune(' '))
	st, _ = s.Controller().State(1)
	if st.Values["flag"] != "true" {
		t.Fatalf("toggle value = %q, want true", st.Values["flag"])
	}

	// Tab to Color select: Right skips disabled Gray and picks Blue.
	s.HandleKey(keyCode(input.KeyTab))
	s.HandleKey(keyCode(input.KeyRight))
	st, _ = s.Controller().State(1)
	if st.Values["color"] != "blue" {
		t.Fatalf("select value = %q, want blue (skipping disabled gray)", st.Values["color"])
	}

	// Tab to Gain slider: Right increases 0 -> 3, End jumps to 6, Home jumps to -6.
	s.HandleKey(keyCode(input.KeyTab))
	s.HandleKey(keyCode(input.KeyRight))
	st, _ = s.Controller().State(1)
	if st.Values["gain"] != "3" {
		t.Fatalf("slider after Right = %q, want 3", st.Values["gain"])
	}
	s.HandleKey(keyCode(input.KeyEnd))
	st, _ = s.Controller().State(1)
	if st.Values["gain"] != "6" {
		t.Fatalf("slider after End = %q, want 6", st.Values["gain"])
	}
	s.HandleKey(keyCode(input.KeyHome))
	st, _ = s.Controller().State(1)
	if st.Values["gain"] != "-6" {
		t.Fatalf("slider after Home = %q, want -6", st.Values["gain"])
	}

	// Alt+Left triggers Back (opens leave prompt since form is dirty).
	s.HandleKey(input.Key{Code: input.KeyLeft, Mods: input.ModAlt})
	if s.asking == nil {
		t.Fatal("Alt+Left on dirty form should open leave prompt")
	}
	// Discard via Right -> Enter (form has no Draft, so buttons are Keep Editing, Discard Changes).
	s.HandleKey(keyCode(input.KeyRight))
	s.HandleKey(keyCode(input.KeyEnter))
	if s.Controller().Depth() != 1 {
		t.Fatalf("expected Back to return to /home; depth=%d", s.Controller().Depth())
	}
}

func TestTUIComboboxRendersAsChoicePicker(t *testing.T) {
	ui, err := nativeui.New("/home", nativeui.Route{
		Path: "/home",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Issue",
				Form: &nativeui.Form{
					Fields: []nativeui.Field{{
						Key:   "project",
						Label: "Project",
						Kind:  nativeui.FieldCombobox,
						Value: "alpha",
						Options: []nativeui.Option{
							{Value: "alpha", Label: "Alpha Launch"},
							{Value: "old", Label: "Old Archive", Disabled: true},
							{Value: "beta", Label: "Beta Migration"},
						},
					}},
				},
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	app, _, _ := newRuntimeApp(t, ui, nil)
	s := NewSession(app, Options{})
	s.Start(t.TempDir())
	defer s.Shutdown()

	renderText := func() string {
		buf := s.Render(80, 24)
		var out strings.Builder
		for y := 0; y < buf.Height(); y++ {
			for x := 0; x < buf.Width(); x++ {
				out.WriteString(buf.At(x, y).Text)
			}
			out.WriteByte('\n')
		}
		return out.String()
	}

	frame := renderText()
	if !strings.Contains(frame, "Alpha Launch") {
		t.Fatalf("TUI combobox must display option label rather than raw token:\n%s", frame)
	}
	// Right cycles past disabled Old Archive to Beta Migration.
	s.HandleKey(keyCode(input.KeyRight))
	st, ok := s.Controller().State(0)
	if !ok || st.Values["project"] != "beta" {
		t.Fatalf("TUI combobox value after Right = %q (ok=%v), want beta", st.Values["project"], ok)
	}
	frame = renderText()
	if !strings.Contains(frame, "Beta Migration") {
		t.Fatalf("TUI combobox must render newly selected option label:\n%s", frame)
	}
}
