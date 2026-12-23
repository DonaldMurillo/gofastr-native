package nativeui

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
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
			name:     "reserved composer edit value key",
			composer: &Composer{Action: "send", ValueKey: ComposerEditValueKey},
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

func TestComposerHeaderAndTriggersRoundTripAndAdmission(t *testing.T) {
	var events []string
	var lastValues map[string]string

	headerBtn := ButtonNode("Dismiss", "clear_quote", nil).WithID("clear_quote_btn")
	headerLink := View{Kind: ViewButton, Label: "Open", Destination: "/item/1"}
	headerView := HStack(8, TextNode("Replying to message", nil), headerLink, headerBtn)
	triggers := []ComposerTrigger{
		{
			Prefix:       "@",
			Label:        "Recipients",
			Presentation: "popover",
			QueryAction:  "search_recipients",
			Items: []ComposerTriggerItem{
				{
					ID:         "u1",
					Label:      "Alice Chen",
					Subtitle:   "Design",
					Badge:      "lead",
					Icon:       IconInfo,
					Tint:       "#3B82F6",
					Keywords:   "alice design",
					InsertText: "<@u1>",
					TokenLabel: "@Alice",
				},
				{
					ID:     "u2",
					Label:  "Invite member",
					Action: "invite_member",
					Values: map[string]string{"role": "editor"},
				},
			},
		},
		{
			Prefix:       "[[",
			Label:        "Documents",
			Presentation: "sheet",
			Items: []ComposerTriggerItem{
				{ID: "doc_1", Label: "Launch Plan", InsertText: "[[doc_1]]", TokenLabel: "Launch Plan", Tint: "#10B981"},
			},
		},
		{
			Prefix:       "/",
			Label:        "Quick command",
			Presentation: "action",
			Action:       "open_commands",
		},
	}

	app, err := New("/chat",
		Route{
			Path: "/chat",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{
					Title: "Chat",
					Text:  "Welcome",
					Composer: &Composer{
						Action:    "send",
						Multiline: true,
						Header:    &headerView,
						Triggers:  triggers,
					},
				}, nil
			},
			Actions: map[string]Handle{
				"send": func(_ context.Context, req Request) (Result, error) {
					events = append(events, "send:"+req.Values["body"])
					return Result{}, nil
				},
				"clear_quote": func(_ context.Context, req Request) (Result, error) {
					events = append(events, "clear_quote")
					lastValues = req.Values
					return Result{Announcement: "Cleared"}, nil
				},
				"search_recipients": func(_ context.Context, req Request) (Result, error) {
					events = append(events, "query:"+req.Values["trigger"]+":"+req.Values["query"])
					lastValues = req.Values
					return Result{}, nil
				},
				"invite_member": func(_ context.Context, req Request) (Result, error) {
					events = append(events, "invite:"+req.Values["role"]+":"+req.Values["itemId"])
					lastValues = req.Values
					return Result{}, nil
				},
				"open_commands": func(_ context.Context, req Request) (Result, error) {
					events = append(events, "cmd:"+req.Values["trigger"])
					lastValues = req.Values
					return Result{}, nil
				},
			},
		},
		Route{
			Path: "/item/{id}",
			Screen: func(_ context.Context, req Request) (Screen, error) {
				return Screen{Title: "Item " + req.Params["id"], Text: "Details"}, nil
			},
		},
	)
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
	if comp == nil || comp.Header == nil || len(comp.Header.Children) != 3 {
		t.Fatalf("unexpected decoded composer header: %+v", comp)
	}
	if len(comp.Triggers) != 3 || comp.Triggers[0].Prefix != "@" || comp.Triggers[1].Prefix != "[[" || comp.Triggers[2].Prefix != "/" {
		t.Fatalf("unexpected decoded composer triggers: %+v", comp.Triggers)
	}
	if comp.Triggers[0].Items[0].TokenLabel != "@Alice" || comp.Triggers[0].Items[0].InsertText != "<@u1>" || comp.Triggers[0].Items[0].Tint != "#3B82F6" {
		t.Fatalf("unexpected decoded trigger item: %+v", comp.Triggers[0].Items[0])
	}

	// Verify deep cloning: mutating caller slices/maps does not alter rendered screen.
	screen, err := app.Render(ctx, "/chat", nil)
	if err != nil {
		t.Fatal(err)
	}
	triggers[0].Items[1].Values["role"] = "mutated"
	headerView.Children[0].Text = "mutated"
	if screen.Composer.Triggers[0].Items[1].Values["role"] != "editor" {
		t.Fatalf("trigger item values were not deep-cloned")
	}
	if screen.Composer.Header.Children[0].Text != "Replying to message" {
		t.Fatalf("composer header was not deep-cloned")
	}

	// Admit header action, trigger action, queryAction, and item action as non-committing.
	if _, err := app.Dispatch(ctx, "/chat", "clear_quote", nil); err != nil {
		t.Fatalf("clear_quote failed: %v", err)
	}
	if _, err := app.Dispatch(ctx, "/chat", "search_recipients", map[string]string{"trigger": "@", "query": "al"}); err != nil {
		t.Fatalf("search_recipients failed: %v", err)
	}
	if _, err := app.Dispatch(ctx, "/chat", "invite_member", map[string]string{"role": "editor", "trigger": "@", "itemId": "u2"}); err != nil {
		t.Fatalf("invite_member failed: %v", err)
	}
	if _, err := app.Dispatch(ctx, "/chat", "open_commands", map[string]string{"trigger": "/"}); err != nil {
		t.Fatalf("open_commands failed: %v", err)
	}
	if got := strings.Join(events, ","); got != "clear_quote,query:@:al,invite:editor:u2,cmd:/" {
		t.Fatalf("unexpected events: %s (lastValues=%v)", got, lastValues)
	}

	// Verify non-committing runtime semantics: an error on a trigger/header action
	// reports an ordinary error rather than an unknown commit outcome.
	errApp, err := New("/chat", Route{
		Path: "/chat",
		Screen: func(context.Context, Request) (Screen, error) {
			hdr := HStack(4, ButtonNode("Clear", "clear_quote", nil))
			return Screen{
				Title: "Chat",
				Text:  "Hi",
				Composer: &Composer{
					Action: "send",
					Header: &hdr,
					Triggers: []ComposerTrigger{
						{Prefix: "@", QueryAction: "search_q", Items: []ComposerTriggerItem{{ID: "i1", Label: "One", Action: "item_act"}}},
						{Prefix: "/", Presentation: "action", Action: "slash_act"},
					},
				},
			}, nil
		},
		Actions: map[string]Handle{
			"send":        func(context.Context, Request) (Result, error) { return Result{}, nil },
			"clear_quote": func(context.Context, Request) (Result, error) { return Result{}, errors.New("boom") },
			"search_q":    func(context.Context, Request) (Result, error) { return Result{}, errors.New("boom") },
			"item_act":    func(context.Context, Request) (Result, error) { return Result{}, errors.New("boom") },
			"slash_act":   func(context.Context, Request) (Result, error) { return Result{}, errors.New("boom") },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(errApp, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hello := rt.Handle(ctx, Command{Version: 1, Kind: "hello", Hello: &Hello{Minimum: 1, Maximum: 1, Renderer: "uikit",
		Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable}}})
	opened := rt.Handle(ctx, Command{Version: 1, Connection: hello.Connection, Kind: "open", Route: "/chat"})
	for i, act := range []string{"clear_quote", "search_q", "item_act", "slash_act"} {
		acted := rt.Handle(ctx, Command{Version: 1, Connection: hello.Connection, Instance: opened.Instance, Revision: opened.Revision,
			Kind: "action", RequestID: "r-" + act + "-" + string(rune('0'+i)), Action: act})
		if acted.Error == nil || acted.Error.Code == "unknown" {
			t.Fatalf("non-committing composer action %q must not report unknown commit outcome, got %+v", act, acted.Error)
		}
	}

	// When Composer.Disabled is true, header and trigger actions are refused.
	disabledApp, err := New("/chat", Route{
		Path: "/chat",
		Screen: func(context.Context, Request) (Screen, error) {
			hdr := HStack(4, ButtonNode("Clear", "clear_quote", nil))
			return Screen{
				Title: "Archived",
				Text:  "Locked",
				Composer: &Composer{
					Action:   "send",
					Disabled: true,
					Header:   &hdr,
					Triggers: []ComposerTrigger{
						{Prefix: "@", QueryAction: "search_q", Items: []ComposerTriggerItem{{ID: "i1", Label: "One", Action: "item_act"}}},
						{Prefix: "/", Presentation: "action", Action: "slash_act"},
					},
				},
			}, nil
		},
		Actions: map[string]Handle{
			"send":        func(context.Context, Request) (Result, error) { t.Fatal("must not run"); return Result{}, nil },
			"clear_quote": func(context.Context, Request) (Result, error) { t.Fatal("must not run"); return Result{}, nil },
			"search_q":    func(context.Context, Request) (Result, error) { t.Fatal("must not run"); return Result{}, nil },
			"item_act":    func(context.Context, Request) (Result, error) { t.Fatal("must not run"); return Result{}, nil },
			"slash_act":   func(context.Context, Request) (Result, error) { t.Fatal("must not run"); return Result{}, nil },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, act := range []string{"clear_quote", "search_q", "item_act", "slash_act"} {
		if _, err := disabledApp.Dispatch(ctx, "/chat", act, nil); err == nil || !errors.Is(err, ErrUnknownAction) {
			t.Fatalf("disabled composer must refuse %q with ErrUnknownAction, got %v", act, err)
		}
	}
}

func TestComposerHeaderAndTriggersValidation(t *testing.T) {
	noop := func(context.Context, Request) (Result, error) { return Result{}, nil }
	baseActions := map[string]Handle{
		"send": noop, "a1": noop, "q1": noop, "move": noop, "drop": noop,
	}
	makeItems := func(n int) []ComposerTriggerItem {
		out := make([]ComposerTriggerItem, n)
		for i := range n {
			v := i
			var b []byte
			if v == 0 {
				b = []byte{'0'}
			} else {
				for v > 0 {
					b = append([]byte{byte('0' + v%10)}, b...)
					v /= 10
				}
			}
			out[i] = ComposerTriggerItem{ID: "i_" + string(b), Label: "Item"}
		}
		return out
	}

	invalidHeaderView := View{Kind: "not-a-real-kind"}
	headerSendCollision := HStack(4, ButtonNode("Bad", "send", nil))
	headerReorderCollision := HStack(4, ButtonNode("Bad", "move", nil))
	headerDropCollision := HStack(4, ButtonNode("Bad", "drop", nil))
	headerBadDest := HStack(4, View{Kind: ViewButton, Label: "Broken", Destination: "/does-not-exist"})
	tooManyTriggers := make([]ComposerTrigger, MaxComposerTriggers+1)
	prefixes := []string{"@", "#", "/", ":", "$", "!", "+", "~", "?"}
	for i := range tooManyTriggers {
		tooManyTriggers[i] = ComposerTrigger{Prefix: prefixes[i]}
	}
	tooManyValues := map[string]string{}
	for i := range maxActionValueKeys + 1 {
		tooManyValues["k"+string(rune('a'+i))] = "v"
	}

	// Combined Screen.View + Composer.Header node budget check.
	bigViewChildren := make([]View, maxViewNodes-2)
	for i := range bigViewChildren {
		bigViewChildren[i] = TextNode("x", nil)
	}
	bigScreenView := VStack(0, bigViewChildren...)
	twoNodeHeader := HStack(0, TextNode("overflow", nil))

	cases := []struct {
		name           string
		view           *View
		composer       *Composer
		list           *List
		fileDropAction string
		screenActions  []Action
	}{
		{
			name:     "invalid header view",
			composer: &Composer{Action: "send", Header: &invalidHeaderView},
		},
		{
			name:     "header action collides with composer action",
			composer: &Composer{Action: "send", Header: &headerSendCollision},
		},
		{
			name:     "header action collides with list reorder",
			composer: &Composer{Action: "send", Header: &headerReorderCollision},
			list:     &List{ReorderAction: "move"},
		},
		{
			name:           "header action collides with file drop",
			composer:       &Composer{Action: "send", Header: &headerDropCollision},
			fileDropAction: "drop",
			screenActions:  []Action{{ID: "drop", Label: "Drop"}},
		},
		{
			name:     "header invalid destination",
			composer: &Composer{Action: "send", Header: &headerBadDest},
		},
		{
			name:     "combined view and composer header exceeds node budget",
			view:     &bigScreenView,
			composer: &Composer{Action: "send", Header: &twoNodeHeader},
		},
		{
			name:     "too many triggers",
			composer: &Composer{Action: "send", Triggers: tooManyTriggers},
		},
		{
			name:     "empty trigger prefix",
			composer: &Composer{Action: "send", Triggers: []ComposerTrigger{{Prefix: ""}}},
		},
		{
			name:     "whitespace in trigger prefix",
			composer: &Composer{Action: "send", Triggers: []ComposerTrigger{{Prefix: "@ "}}},
		},
		{
			name:     "overlong trigger prefix",
			composer: &Composer{Action: "send", Triggers: []ComposerTrigger{{Prefix: "[[["}}},
		},
		{
			name:     "non-ascii trigger prefix",
			composer: &Composer{Action: "send", Triggers: []ComposerTrigger{{Prefix: "é"}}},
		},
		{
			name:     "duplicate trigger prefix",
			composer: &Composer{Action: "send", Triggers: []ComposerTrigger{{Prefix: "@"}, {Prefix: "@"}}},
		},
		{
			name:     "overlong trigger label",
			composer: &Composer{Action: "send", Triggers: []ComposerTrigger{{Prefix: "@", Label: strings.Repeat("a", 65)}}},
		},
		{
			name:     "unsupported trigger presentation",
			composer: &Composer{Action: "send", Triggers: []ComposerTrigger{{Prefix: "@", Presentation: "dialog"}}},
		},
		{
			name:     "action presentation requires action",
			composer: &Composer{Action: "send", Triggers: []ComposerTrigger{{Prefix: "/", Presentation: "action"}}},
		},
		{
			name:     "undeclared trigger action",
			composer: &Composer{Action: "send", Triggers: []ComposerTrigger{{Prefix: "/", Presentation: "action", Action: "missing"}}},
		},
		{
			name:     "trigger action collides with composer action",
			composer: &Composer{Action: "send", Triggers: []ComposerTrigger{{Prefix: "/", Presentation: "action", Action: "send"}}},
		},
		{
			name:     "trigger queryAction collides with reorder action",
			composer: &Composer{Action: "send", Triggers: []ComposerTrigger{{Prefix: "@", QueryAction: "move"}}},
			list:     &List{ReorderAction: "move"},
		},
		{
			name:           "trigger item action collides with file drop action",
			composer:       &Composer{Action: "send", Triggers: []ComposerTrigger{{Prefix: "@", Items: []ComposerTriggerItem{{ID: "i1", Label: "One", Action: "drop"}}}}},
			fileDropAction: "drop",
			screenActions:  []Action{{ID: "drop", Label: "Drop"}},
		},
		{
			name:     "too many items on one trigger",
			composer: &Composer{Action: "send", Triggers: []ComposerTrigger{{Prefix: "@", Items: makeItems(MaxComposerTriggerItems + 1)}}},
		},
		{
			name: "too many total items across triggers",
			composer: &Composer{Action: "send", Triggers: []ComposerTrigger{
				{Prefix: "@", Items: makeItems(MaxComposerTriggerItems)},
				{Prefix: "#", Items: makeItems(MaxComposerTriggerItems)},
				{Prefix: ":", Items: makeItems(1)},
			}},
		},
		{
			name:     "duplicate item id",
			composer: &Composer{Action: "send", Triggers: []ComposerTrigger{{Prefix: "@", Items: []ComposerTriggerItem{{ID: "dup", Label: "A"}, {ID: "dup", Label: "B"}}}}},
		},
		{
			name:     "invalid item id token",
			composer: &Composer{Action: "send", Triggers: []ComposerTrigger{{Prefix: "@", Items: []ComposerTriggerItem{{ID: "bad id", Label: "A"}}}}},
		},
		{
			name:     "empty item label",
			composer: &Composer{Action: "send", Triggers: []ComposerTrigger{{Prefix: "@", Items: []ComposerTriggerItem{{ID: "i1", Label: "  "}}}}},
		},
		{
			name:     "overlong item subtitle",
			composer: &Composer{Action: "send", Triggers: []ComposerTrigger{{Prefix: "@", Items: []ComposerTriggerItem{{ID: "i1", Label: "A", Subtitle: strings.Repeat("s", 161)}}}}},
		},
		{
			name:     "overlong item badge",
			composer: &Composer{Action: "send", Triggers: []ComposerTrigger{{Prefix: "@", Items: []ComposerTriggerItem{{ID: "i1", Label: "A", Badge: strings.Repeat("b", 33)}}}}},
		},
		{
			name:     "unknown item icon",
			composer: &Composer{Action: "send", Triggers: []ComposerTrigger{{Prefix: "@", Items: []ComposerTriggerItem{{ID: "i1", Label: "A", Icon: "bogus"}}}}},
		},
		{
			name:     "invalid item tint alpha hex",
			composer: &Composer{Action: "send", Triggers: []ComposerTrigger{{Prefix: "@", Items: []ComposerTriggerItem{{ID: "i1", Label: "A", Tint: "#11223344"}}}}},
		},
		{
			name:     "invalid item tint name",
			composer: &Composer{Action: "send", Triggers: []ComposerTrigger{{Prefix: "@", Items: []ComposerTriggerItem{{ID: "i1", Label: "A", Tint: "blue"}}}}},
		},
		{
			name:     "overlong item keywords",
			composer: &Composer{Action: "send", Triggers: []ComposerTrigger{{Prefix: "@", Items: []ComposerTriggerItem{{ID: "i1", Label: "A", Keywords: strings.Repeat("k", 161)}}}}},
		},
		{
			name:     "overlong item insertText",
			composer: &Composer{Action: "send", Triggers: []ComposerTrigger{{Prefix: "@", Items: []ComposerTriggerItem{{ID: "i1", Label: "A", InsertText: strings.Repeat("t", 513)}}}}},
		},
		{
			name:     "overlong item tokenLabel",
			composer: &Composer{Action: "send", Triggers: []ComposerTrigger{{Prefix: "@", Items: []ComposerTriggerItem{{ID: "i1", Label: "A", TokenLabel: strings.Repeat("p", 97)}}}}},
		},
		{
			name:     "reserved key in item values",
			composer: &Composer{Action: "send", Triggers: []ComposerTrigger{{Prefix: "@", Items: []ComposerTriggerItem{{ID: "i1", Label: "A", Action: "a1", Values: map[string]string{"row": "1"}}}}}},
		},
		{
			name:     "too many item values",
			composer: &Composer{Action: "send", Triggers: []ComposerTrigger{{Prefix: "@", Items: []ComposerTriggerItem{{ID: "i1", Label: "A", Action: "a1", Values: tooManyValues}}}}},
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
					switch {
					case tc.view != nil:
						scr.View = tc.view
					case tc.list != nil:
						scr.List = tc.list
					default:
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

func TestComposerIconAddDictationMenuAndInsert(t *testing.T) {
	t.Parallel()
	app, err := New("/", Route{
		Path: "/",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{
				Title: "Chat",
				Text:  "Messages",
				Composer: &Composer{
					Action:    "send",
					Multiline: true,
					LeadingActions: []ComposerAction{
						{
							ID:    "add_menu",
							Label: "Add",
							Icon:  IconAdd,
							Menu: []ComposerMenuItem{
								{ID: "pick_file", Label: "Attach File", Icon: IconFile, Action: "attach_file", Values: map[string]string{"kind": "file"}},
								{ID: "link_issue", Label: "Link Issue", ActivateTrigger: "#"},
								{ID: "disabled_item", Label: "Disabled", Action: "disabled_act", Disabled: true},
							},
						},
					},
					TrailingActions: []ComposerAction{
						{ID: "dictate", Label: "Dictate", Icon: IconAudio, Dictate: &ComposerDictation{}},
					},
					Triggers: []ComposerTrigger{
						{
							Prefix: "#",
							Label:  "Issues",
							Items:  []ComposerTriggerItem{{ID: "t1", Label: "ENG-42", InsertText: "[ENG-42](/task/ENG-42)", TokenLabel: "#ENG-42", Tint: "#10B981"}},
						},
					},
				},
			}, nil
		},
		Actions: map[string]Handle{
			"send": func(context.Context, Request) (Result, error) {
				return Result{}, nil
			},
			"attach_file": func(_ context.Context, req Request) (Result, error) {
				return Result{
					Announcement: "Attached " + req.Values["kind"],
					ComposerInsert: &ComposerInsert{
						Text:       "[spec.pdf](/files/7)",
						TokenLabel: "spec.pdf",
						Tint:       "#6366F1",
					},
				}, nil
			},
			"disabled_act": func(context.Context, Request) (Result, error) {
				return Result{}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	screen, err := app.Render(context.Background(), "/", nil)
	if err != nil {
		t.Fatalf("render failed: %v", err)
	}
	if screen.Composer == nil {
		t.Fatal("expected composer")
	}
	if got := screen.Composer.LeadingActions[0].Icon; got != IconAdd {
		t.Fatalf("leading icon = %q, want %q", got, IconAdd)
	}
	if got := screen.Composer.TrailingActions[0].Dictate; got == nil || got.Policy != "preferOnDevice" {
		t.Fatalf("dictate default policy = %#v, want preferOnDevice", got)
	}

	resp, err := app.Dispatch(context.Background(), "/", "attach_file", map[string]string{"kind": "file"})
	if err != nil {
		t.Fatalf("dispatch menu action failed: %v", err)
	}
	if resp.ComposerInsert == nil || resp.ComposerInsert.Text != "[spec.pdf](/files/7)" || resp.ComposerInsert.TokenLabel != "spec.pdf" || resp.ComposerInsert.Tint != "#6366F1" {
		t.Fatalf("unexpected ComposerInsert: %#v", resp.ComposerInsert)
	}

	for _, blocked := range []string{"dictate", "add_menu", "disabled_act"} {
		if _, err := app.Dispatch(context.Background(), "/", blocked, nil); err == nil {
			t.Fatalf("expected action %q to be refused", blocked)
		}
	}

	badApp, err := New("/", Route{
		Path: "/",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Bad", Text: "x", Composer: &Composer{Action: "send", LeadingActions: []ComposerAction{{ID: "bad", Label: "Bad"}}}}, nil
		},
		Actions: map[string]Handle{
			"send": func(context.Context, Request) (Result, error) { return Result{}, nil },
			"bad": func(context.Context, Request) (Result, error) {
				return Result{ComposerInsert: &ComposerInsert{Text: "hi", Tint: "not-hex"}}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := badApp.Dispatch(context.Background(), "/", "bad", nil); err == nil {
		t.Fatal("expected invalid ComposerInsert tint to fail")
	}

	invalidComposers := []struct {
		name     string
		composer *Composer
	}{
		{
			name: "dictate and menu conflict",
			composer: &Composer{
				Action: "send",
				LeadingActions: []ComposerAction{{
					ID:      "both",
					Label:   "Both",
					Dictate: &ComposerDictation{},
					Menu:    []ComposerMenuItem{{ID: "m1", Label: "Item", Action: "attach_file"}},
				}},
			},
		},
		{
			name: "unknown activateTrigger on action",
			composer: &Composer{
				Action:         "send",
				LeadingActions: []ComposerAction{{ID: "trig", Label: "Trig", ActivateTrigger: "#"}},
			},
		},
		{
			name: "menu item with both action and trigger",
			composer: &Composer{
				Action:   "send",
				Triggers: []ComposerTrigger{{Prefix: "#"}},
				LeadingActions: []ComposerAction{{
					ID:    "m",
					Label: "Menu",
					Menu:  []ComposerMenuItem{{ID: "x", Label: "X", Action: "attach_file", ActivateTrigger: "#"}},
				}},
			},
		},
		{
			name: "menu item with neither action nor trigger",
			composer: &Composer{
				Action: "send",
				LeadingActions: []ComposerAction{{
					ID:    "m",
					Label: "Menu",
					Menu:  []ComposerMenuItem{{ID: "x", Label: "X"}},
				}},
			},
		},
		{
			name: "invalid dictation policy",
			composer: &Composer{
				Action:          "send",
				TrailingActions: []ComposerAction{{ID: "d", Label: "Dictate", Dictate: &ComposerDictation{Policy: "bogus"}}},
			},
		},
	}
	for _, tc := range invalidComposers {
		t.Run(tc.name, func(t *testing.T) {
			a, err := New("/", Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "T", Text: "x", Composer: tc.composer}, nil
				},
				Actions: map[string]Handle{
					"send":        func(context.Context, Request) (Result, error) { return Result{}, nil },
					"attach_file": func(context.Context, Request) (Result, error) { return Result{}, nil },
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := a.Render(context.Background(), "/", nil); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}
}

func TestComposerEditAndAllowEmpty(t *testing.T) {
	t.Parallel()
	composer := Composer{Action: "send", Multiline: true}
	var got []string
	var editID string
	app, err := New("/", Route{
		Path: "/",
		Screen: func(context.Context, Request) (Screen, error) {
			c := composer
			return Screen{Title: "Chat", Text: "Messages", Composer: &c}, nil
		},
		Actions: map[string]Handle{"send": func(_ context.Context, req Request) (Result, error) {
			got = append(got, req.Values["body"])
			editID = req.Values[ComposerEditValueKey]
			return Result{}, nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := app.Dispatch(ctx, "/", "send", map[string]string{"body": " "}); err == nil {
		t.Fatal("an empty text was sent")
	}
	composer.AllowEmpty = true
	if _, err := app.Dispatch(ctx, "/", "send", map[string]string{"body": ""}); err != nil || len(got) != 1 || got[0] != "" {
		t.Fatalf("allowEmpty: %v %q", err, got)
	}

	composer.Edit = &ComposerEdit{ID: "m4", Content: []ComposerInsert{{Text: "See "}, {Text: "[spec.pdf](/files/9)", TokenLabel: "spec.pdf", Tint: "#6366F1"}, {Text: "\n"}}}
	screen, err := app.Render(ctx, "/", nil)
	if err != nil {
		t.Fatal(err)
	}
	if text := screen.Composer.Edit.Text(); text != "See [spec.pdf](/files/9)\n" {
		t.Fatalf("text %q", text)
	}
	screen.Composer.Edit.Content[0].Text = "changed"
	if composer.Edit.Content[0].Text != "See " {
		t.Fatal("the rendered screen shares the app's content")
	}
	for _, values := range []map[string]string{
		{"body": "no identity"},
		{"body": "stale edit", ComposerEditValueKey: "m5"},
	} {
		if _, err := app.Dispatch(ctx, "/", "send", values); err == nil || len(got) != 1 {
			t.Fatalf("unexpected dispatch for %v: %v, sends %q", values, err, got)
		}
	}
	if _, err := app.Dispatch(ctx, "/", "send", map[string]string{"body": "updated", ComposerEditValueKey: "m4"}); err != nil || len(got) != 2 || editID != "m4" {
		t.Fatalf("edit send: %v, sends %q, edit ID %q", err, got, editID)
	}
	if _, err := app.Dispatch(ctx, "/", "send", map[string]string{"body": "new", ComposerEditValueKey: ""}); err != nil || len(got) != 3 || editID != "" {
		t.Fatalf("draft send on a screen still showing the edit: %v, sends %q, edit ID %q", err, got, editID)
	}
	composer.Edit = nil
	if _, err := app.Dispatch(ctx, "/", "send", map[string]string{"body": "stale edit", ComposerEditValueKey: "m4"}); err == nil || len(got) != 3 {
		t.Fatalf("unexpected edit dispatch after cancel: %v, sends %q", err, got)
	}

	for name, edit := range map[string]ComposerEdit{
		"no id":       {Content: []ComposerInsert{{Text: "a"}}},
		"long id":     {ID: strings.Repeat("a", 129)},
		"empty part":  {ID: "m4", Content: []ComposerInsert{{}}},
		"blank label": {ID: "m4", Content: []ComposerInsert{{Text: "a", TokenLabel: " "}}},
		"bad tint":    {ID: "m4", Content: []ComposerInsert{{Text: "a", TokenLabel: "a", Tint: "red"}}},
		"many parts":  {ID: "m4", Content: slices.Repeat([]ComposerInsert{{Text: "a"}}, MaxComposerEditParts+1)},
		"too long":    {ID: "m4", Content: []ComposerInsert{{Text: strings.Repeat("a", DefaultComposerMaxLength+1)}}},
	} {
		composer.Edit = &edit
		if _, err := app.Render(ctx, "/", nil); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
