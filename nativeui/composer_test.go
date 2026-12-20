package nativeui

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestComposerDefaultsAndInlineDispatch(t *testing.T) {
	var messages []string
	app, err := New("/chat/1", Route{
		Path: "/chat/{id}",
		Screen: func(_ context.Context, req Request) (Screen, error) {
			return Screen{
				Title: "Channel " + req.Params["id"],
				Text:  strings.Join(messages, "\n") + " ",
				Composer: &Composer{
					Action:      "send",
					Placeholder: "Message #general…",
					AutoScroll:  true,
				},
			}, nil
		},
		Actions: map[string]Handle{
			"send": func(_ context.Context, req Request) (Result, error) {
				body := strings.TrimSpace(req.Values["body"])
				if body == "" {
					return Result{}, &ActionError{Code: "validation", Message: "Empty message"}
				}
				messages = append(messages, body)
				return Result{Haptic: "success", Announcement: "Message sent"}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	screen, err := app.Render(ctx, "/chat/1", nil)
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}
	if screen.Composer == nil {
		t.Fatal("expected Composer on rendered screen")
	}
	if screen.Composer.ValueKey != "body" {
		t.Fatalf("expected default ValueKey %q, got %q", "body", screen.Composer.ValueKey)
	}
	if screen.Composer.SendLabel != "Send" {
		t.Fatalf("expected default SendLabel %q, got %q", "Send", screen.Composer.SendLabel)
	}
	if !screen.Composer.AutoScroll || screen.Composer.Placeholder != "Message #general…" {
		t.Fatalf("unexpected composer fields: %+v", screen.Composer)
	}

	resp, err := app.Dispatch(ctx, "/chat/1", "send", map[string]string{"body": "Hello inline"})
	if err != nil {
		t.Fatalf("Dispatch composer action failed: %v", err)
	}
	if resp.Navigation != nil {
		t.Fatalf("expected inline action without navigation, got %+v", resp.Navigation)
	}
	if resp.Announcement != "Message sent" || resp.Haptic != "success" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if len(messages) != 1 || messages[0] != "Hello inline" {
		t.Fatalf("expected message persisted, got %v", messages)
	}

	// Verify JSON wire format includes composer.
	raw, err := app.RenderJSON(ctx, "/chat/1", "{}")
	if err != nil {
		t.Fatal(err)
	}
	var decoded Response
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Screen == nil || decoded.Screen.Composer == nil || decoded.Screen.Composer.Action != "send" || decoded.Screen.Composer.ValueKey != "body" || decoded.Screen.Composer.SendLabel != "Send" {
		t.Fatalf("unexpected decoded composer wire payload: %s", raw)
	}
}

func TestComposerCustomValueKeyAndRuntimeRoundTrip(t *testing.T) {
	var received string
	app, err := New("/chat", Route{
		Path: "/chat",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{
				Title: "Chat",
				Text:  "Messages",
				Composer: &Composer{
					Action:    "post",
					ValueKey:  "message",
					SendLabel: "Post",
				},
			}, nil
		},
		Actions: map[string]Handle{
			"post": func(_ context.Context, req Request) (Result, error) {
				received = req.Values["message"]
				return Result{Haptic: "success", Announcement: "Posted"}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	rt, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	hello := rt.Handle(ctx, Command{
		Version: 1,
		Kind:    "hello",
		Hello: &Hello{
			Minimum:  1,
			Maximum:  1,
			Renderer: "uikit",
			Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable,
				CapabilityEditor:     SupportAvailable,
			},
		},
	})
	if hello.Error != nil {
		t.Fatalf("hello failed: %+v", hello.Error)
	}
	opened := rt.Handle(ctx, Command{
		Version:    1,
		Connection: hello.Connection,
		Kind:       "open",
		Route:      "/chat",
	})
	if opened.Error != nil || opened.Screen == nil || opened.Screen.Composer == nil {
		t.Fatalf("open failed: %+v", opened)
	}
	acted := rt.Handle(ctx, Command{
		Version:    1,
		Connection: hello.Connection,
		Instance:   opened.Instance,
		Revision:   opened.Revision,
		Kind:       "action",
		RequestID:  "req-1",
		Action:     "post",
		Values:     map[string]string{"message": "Hello via runtime"},
	})
	if acted.Error != nil {
		t.Fatalf("action failed: %+v", acted.Error)
	}
	completed := rt.Handle(ctx, Command{
		Version:    1,
		Connection: hello.Connection,
		Instance:   opened.Instance,
		Revision:   opened.Revision,
		Kind:       "complete",
		RequestID:  "req-1",
	})
	if completed.Error != nil || completed.Response == nil {
		t.Fatalf("complete failed: %+v", completed)
	}
	if received != "Hello via runtime" {
		t.Fatalf("expected runtime composer value %q, got %q", "Hello via runtime", received)
	}
	if completed.Response.Navigation != nil {
		t.Fatalf("expected no navigation, got %+v", completed.Response.Navigation)
	}
}

func TestComposerDisabledRejectsDispatch(t *testing.T) {
	app, err := New("/chat", Route{
		Path: "/chat",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{
				Title:    "Read Only",
				Text:     "Archived channel",
				Composer: &Composer{Action: "send", Disabled: true},
			}, nil
		},
		Actions: map[string]Handle{
			"send": func(context.Context, Request) (Result, error) {
				t.Fatal("disabled composer action must not run")
				return Result{}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.Dispatch(context.Background(), "/chat", "send", map[string]string{"body": "blocked"}); err == nil || !errors.Is(err, ErrUnknownAction) {
		t.Fatalf("expected disabled composer to reject dispatch with ErrUnknownAction, got %v", err)
	}
}

func TestComposerValidation(t *testing.T) {
	noop := func(context.Context, Request) (Result, error) { return Result{}, nil }
	cases := []struct {
		name           string
		composer       *Composer
		list           *List
		fileDropAction string
		screenActions  []Action
		actions        map[string]Handle
	}{
		{
			name:     "empty action",
			composer: &Composer{Action: ""},
			actions:  map[string]Handle{"send": noop},
		},
		{
			name:     "unregistered action",
			composer: &Composer{Action: "missing"},
			actions:  map[string]Handle{"send": noop},
		},
		{
			name:     "invalid action token",
			composer: &Composer{Action: "bad action"},
			actions:  map[string]Handle{"send": noop},
		},
		{
			name:     "reserved value key row",
			composer: &Composer{Action: "send", ValueKey: "row"},
			actions:  map[string]Handle{"send": noop},
		},
		{
			name:     "reserved value key _csrf",
			composer: &Composer{Action: "send", ValueKey: "_csrf"},
			actions:  map[string]Handle{"send": noop},
		},
		{
			name:     "reserved value key _gfw_selection",
			composer: &Composer{Action: "send", ValueKey: "_gfw_selection"},
			actions:  map[string]Handle{"send": noop},
		},
		{
			name:     "invalid value key token",
			composer: &Composer{Action: "send", ValueKey: "bad key"},
			actions:  map[string]Handle{"send": noop},
		},
		{
			name:     "control char in placeholder",
			composer: &Composer{Action: "send", Placeholder: "Line1\nLine2"},
			actions:  map[string]Handle{"send": noop},
		},
		{
			name:     "control char in send label",
			composer: &Composer{Action: "send", SendLabel: "Send\nNow"},
			actions:  map[string]Handle{"send": noop},
		},
		{
			name:     "conflicts with list reorder action",
			composer: &Composer{Action: "move"},
			list:     &List{ReorderAction: "move"},
			actions:  map[string]Handle{"move": noop},
		},
		{
			name:           "conflicts with file drop action",
			composer:       &Composer{Action: "drop"},
			fileDropAction: "drop",
			screenActions:  []Action{{ID: "drop", Label: "Drop"}},
			actions:        map[string]Handle{"drop": noop},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app, err := New("/", Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					scr := Screen{
						Title:          "Test",
						Composer:       tc.composer,
						FileDropAction: tc.fileDropAction,
						Actions:        tc.screenActions,
					}
					if tc.list != nil {
						scr.List = tc.list
					} else {
						scr.Text = "Content"
					}
					return scr, nil
				},
				Actions: tc.actions,
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := app.Render(context.Background(), "/", nil); err == nil {
				t.Fatalf("expected validation failure for %s", tc.name)
			}
		})
	}
}

func TestComposerMaxLength(t *testing.T) {
	var received []string
	newApp := func(maxLength int) *App {
		app, err := New("/chat", Route{
			Path: "/chat",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Chat", Text: "Messages", Composer: &Composer{Action: "send", MaxLength: maxLength}}, nil
			},
			Actions: map[string]Handle{
				"send": func(_ context.Context, req Request) (Result, error) {
					received = append(received, req.Values["body"])
					return Result{}, nil
				},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return app
	}
	ctx := context.Background()

	screen, err := newApp(0).Render(ctx, "/chat", nil)
	if err != nil {
		t.Fatal(err)
	}
	if screen.Composer.MaxLength != DefaultComposerMaxLength {
		t.Fatalf("default MaxLength = %d, want %d", screen.Composer.MaxLength, DefaultComposerMaxLength)
	}
	if _, err := newApp(0).Dispatch(ctx, "/chat", "send", map[string]string{"body": strings.Repeat("a", DefaultComposerMaxLength+1)}); err == nil {
		t.Fatal("text over the default MaxLength must be rejected")
	}
	if _, err := newApp(MaxComposerLength).Render(ctx, "/chat", nil); err != nil {
		t.Fatalf("MaxLength at the hard cap must be valid: %v", err)
	}
	for _, invalid := range []int{-1, MaxComposerLength + 1} {
		if _, err := newApp(invalid).Render(ctx, "/chat", nil); err == nil || !strings.Contains(err.Error(), "maxLength") {
			t.Fatalf("MaxLength %d must fail validation, got %v", invalid, err)
		}
	}

	app := newApp(5)
	_, err = app.Dispatch(ctx, "/chat", "send", map[string]string{"body": "123456"})
	var failure *ActionError
	if !errors.As(err, &failure) || failure.Code != "validation" || failure.Fields["body"] == "" {
		t.Fatalf("over-long text must be a validation error on the value key, got %v", err)
	}
	if _, err := app.Dispatch(ctx, "/chat", "send", map[string]string{"body": "\xff"}); err == nil {
		t.Fatal("invalid UTF-8 must be rejected")
	}
	for _, accepted := range []string{"12345", "ééééé"} {
		if _, err := app.Dispatch(ctx, "/chat", "send", map[string]string{"body": accepted}); err != nil {
			t.Fatalf("%q fits MaxLength 5 in code points: %v", accepted, err)
		}
	}
	if strings.Join(received, ",") != "12345,ééééé" {
		t.Fatalf("handler must run only for text within MaxLength, got %q", received)
	}
}

// TestComposerActionCommits pins that composer actions are committing: an
// unexpected handler failure is reported as an unknown outcome that is never
// retried, rather than an ordinary internal error.
func TestComposerActionCommits(t *testing.T) {
	app, err := New("/chat", Route{
		Path: "/chat",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Chat", Text: "Messages", Composer: &Composer{Action: "send"}}, nil
		},
		Actions: map[string]Handle{
			"send": func(context.Context, Request) (Result, error) {
				return Result{}, errors.New("store unavailable")
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	hello := rt.Handle(ctx, Command{Version: 1, Kind: "hello", Hello: &Hello{Minimum: 1, Maximum: 1, Renderer: "uikit",
		Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable}}})
	opened := rt.Handle(ctx, Command{Version: 1, Connection: hello.Connection, Kind: "open", Route: "/chat"})
	if opened.Error != nil {
		t.Fatalf("open failed: %+v", opened.Error)
	}
	acted := rt.Handle(ctx, Command{Version: 1, Connection: hello.Connection, Instance: opened.Instance, Revision: opened.Revision,
		Kind: "action", RequestID: "req-1", Action: "send", Values: map[string]string{"body": "Hello"}})
	if acted.Error == nil || acted.Error.Code != "unknown" {
		t.Fatalf("a failed composer send must have an unknown outcome, got %+v", acted.Error)
	}
}

func TestComposerMultilineAndAccessoryActions(t *testing.T) {
	var sent []string
	var attached int
	var dictated int
	app, err := New("/chat", Route{
		Path: "/chat",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{
				Title: "Chat",
				Text:  "Welcome",
				Composer: &Composer{
					Action:      "send",
					Placeholder: "Ask anything",
					AutoScroll:  true,
					Multiline:   true,
					MaxLength:   40,
					LeadingActions: []ComposerAction{
						{ID: "attach", Label: "Attach", Icon: IconFile},
						{ID: "disabled_lead", Label: "Locked", Icon: IconPhoto, Disabled: true},
					},
					TrailingActions: []ComposerAction{
						{ID: "voice", Label: "Voice input", Icon: IconAudio},
					},
				},
			}, nil
		},
		Actions: map[string]Handle{
			"send": func(_ context.Context, req Request) (Result, error) {
				sent = append(sent, req.Values["body"])
				return Result{Announcement: "Sent"}, nil
			},
			"attach": func(context.Context, Request) (Result, error) {
				attached++
				return Result{Announcement: "Attached"}, nil
			},
			"disabled_lead": func(context.Context, Request) (Result, error) {
				t.Fatal("disabled composer action must not run")
				return Result{}, nil
			},
			"voice": func(context.Context, Request) (Result, error) {
				dictated++
				return Result{Announcement: "Listening"}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	raw, err := app.RenderJSON(ctx, "/chat", "{}")
	if err != nil {
		t.Fatalf("RenderJSON failed: %v", err)
	}
	var decoded Response
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		t.Fatal(err)
	}
	comp := decoded.Screen.Composer
	if comp == nil || !comp.Multiline || len(comp.LeadingActions) != 2 || len(comp.TrailingActions) != 1 {
		t.Fatalf("unexpected decoded multiline composer: %+v", comp)
	}
	if comp.LeadingActions[0].ID != "attach" || comp.LeadingActions[0].Icon != IconFile || !comp.LeadingActions[1].Disabled {
		t.Fatalf("unexpected leading actions: %+v", comp.LeadingActions)
	}
	if comp.TrailingActions[0].ID != "voice" || comp.TrailingActions[0].Icon != IconAudio {
		t.Fatalf("unexpected trailing actions: %+v", comp.TrailingActions)
	}

	// Multiline body with embedded newlines within MaxLength succeeds.
	multilineBody := "Line one\nLine two\nLine three"
	if _, err := app.Dispatch(ctx, "/chat", "send", map[string]string{"body": multilineBody}); err != nil {
		t.Fatalf("multiline dispatch failed: %v", err)
	}
	if len(sent) != 1 || sent[0] != multilineBody {
		t.Fatalf("sent = %q, want [%q]", sent, multilineBody)
	}

	// Whitespace-only, newline-only, and missing bodies are rejected in multiline mode.
	for _, blank := range []map[string]string{
		{"body": ""},
		{"body": "   \n\t\n  "},
		{},
	} {
		_, err := app.Dispatch(ctx, "/chat", "send", blank)
		var failure *ActionError
		if !errors.As(err, &failure) || failure.Code != "validation" || failure.Fields["body"] == "" {
			t.Fatalf("blank multiline body %v must fail validation on body, got %v", blank, err)
		}
	}

	// Over-long multiline text is rejected.
	if _, err := app.Dispatch(ctx, "/chat", "send", map[string]string{"body": strings.Repeat("a\n", 21)}); err == nil {
		t.Fatal("over-long multiline text must fail validation")
	}

	// Enabled leading and trailing accessory actions dispatch cleanly.
	if resp, err := app.Dispatch(ctx, "/chat", "attach", nil); err != nil || resp.Announcement != "Attached" {
		t.Fatalf("attach dispatch failed: resp=%+v err=%v", resp, err)
	}
	if resp, err := app.Dispatch(ctx, "/chat", "voice", nil); err != nil || resp.Announcement != "Listening" {
		t.Fatalf("voice dispatch failed: resp=%+v err=%v", resp, err)
	}
	if attached != 1 || dictated != 1 {
		t.Fatalf("attached=%d dictated=%d, want 1, 1", attached, dictated)
	}

	// Disabled composer accessory action is refused.
	if _, err := app.Dispatch(ctx, "/chat", "disabled_lead", nil); err == nil || !errors.Is(err, ErrUnknownAction) {
		t.Fatalf("expected ErrUnknownAction for disabled leading action, got %v", err)
	}

	// When the entire composer is disabled, enabled accessory actions are also refused.
	disabledApp, err := New("/chat", Route{
		Path: "/chat",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{
				Title: "Archived",
				Text:  "Closed",
				Composer: &Composer{
					Action:         "send",
					Disabled:       true,
					LeadingActions: []ComposerAction{{ID: "attach", Label: "Attach", Icon: IconFile}},
				},
			}, nil
		},
		Actions: map[string]Handle{
			"send":   func(context.Context, Request) (Result, error) { return Result{}, nil },
			"attach": func(context.Context, Request) (Result, error) { t.Fatal("must not run"); return Result{}, nil },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := disabledApp.Dispatch(ctx, "/chat", "attach", nil); err == nil || !errors.Is(err, ErrUnknownAction) {
		t.Fatalf("expected ErrUnknownAction when whole composer is disabled, got %v", err)
	}
}

func TestComposerAccessoryValidation(t *testing.T) {
	noop := func(context.Context, Request) (Result, error) { return Result{}, nil }
	baseActions := map[string]Handle{
		"send": noop, "a1": noop, "a2": noop, "a3": noop, "a4": noop, "move": noop, "drop": noop,
	}
	cases := []struct {
		name           string
		composer       *Composer
		list           *List
		fileDropAction string
		screenActions  []Action
	}{
		{
			name: "too many leading actions",
			composer: &Composer{
				Action: "send",
				LeadingActions: []ComposerAction{
					{ID: "a1", Label: "One"},
					{ID: "a2", Label: "Two"},
					{ID: "a3", Label: "Three"},
					{ID: "a4", Label: "Four"},
				},
			},
		},
		{
			name: "too many trailing actions",
			composer: &Composer{
				Action: "send",
				TrailingActions: []ComposerAction{
					{ID: "a1", Label: "One"},
					{ID: "a2", Label: "Two"},
					{ID: "a3", Label: "Three"},
					{ID: "a4", Label: "Four"},
				},
			},
		},
		{
			name: "invalid action id token",
			composer: &Composer{
				Action:         "send",
				LeadingActions: []ComposerAction{{ID: "bad id", Label: "Attach"}},
			},
		},
		{
			name: "undeclared action id",
			composer: &Composer{
				Action:          "send",
				TrailingActions: []ComposerAction{{ID: "undeclared", Label: "Voice"}},
			},
		},
		{
			name: "duplicates composer send action",
			composer: &Composer{
				Action:         "send",
				LeadingActions: []ComposerAction{{ID: "send", Label: "Attach"}},
			},
		},
		{
			name: "duplicates across leading and trailing",
			composer: &Composer{
				Action:          "send",
				LeadingActions:  []ComposerAction{{ID: "a1", Label: "Attach"}},
				TrailingActions: []ComposerAction{{ID: "a1", Label: "Voice"}},
			},
		},
		{
			name: "empty action label",
			composer: &Composer{
				Action:         "send",
				LeadingActions: []ComposerAction{{ID: "a1", Label: "   "}},
			},
		},
		{
			name: "overlong action label",
			composer: &Composer{
				Action:         "send",
				LeadingActions: []ComposerAction{{ID: "a1", Label: strings.Repeat("x", 65)}},
			},
		},
		{
			name: "control char in action label",
			composer: &Composer{
				Action:          "send",
				TrailingActions: []ComposerAction{{ID: "a1", Label: "Voice\nInput"}},
			},
		},
		{
			name: "unknown icon",
			composer: &Composer{
				Action:         "send",
				LeadingActions: []ComposerAction{{ID: "a1", Label: "Attach", Icon: "not-a-real-icon"}},
			},
		},
		{
			name: "conflicts with list reorder action",
			composer: &Composer{
				Action:         "send",
				LeadingActions: []ComposerAction{{ID: "move", Label: "Move"}},
			},
			list: &List{ReorderAction: "move"},
		},
		{
			name: "conflicts with file drop action",
			composer: &Composer{
				Action:          "send",
				TrailingActions: []ComposerAction{{ID: "drop", Label: "Drop"}},
			},
			fileDropAction: "drop",
			screenActions:  []Action{{ID: "drop", Label: "Drop"}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app, err := New("/", Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					scr := Screen{
						Title:          "Test",
						Composer:       tc.composer,
						FileDropAction: tc.fileDropAction,
						Actions:        tc.screenActions,
					}
					if tc.list != nil {
						scr.List = tc.list
					} else {
						scr.Text = "Content"
					}
					return scr, nil
				},
				Actions: baseActions,
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := app.Render(context.Background(), "/", nil); err == nil {
				t.Fatalf("expected validation failure for %s", tc.name)
			}
		})
	}
}
