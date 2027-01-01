package nativeui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/behavior"
)

func composerApp(t *testing.T, path string, screen func(context.Context, Request) (Screen, error), actions map[string]Handle, extra ...Route) *App {
	t.Helper()
	routes := append([]Route{{Path: path, Screen: screen, Actions: actions}}, extra...)
	app, err := New(path, routes...)
	if err != nil {
		t.Fatal(err)
	}
	return app
}

func openComposerRuntime(t *testing.T, app *App, route string) (*Runtime, string, Reply) {
	t.Helper()
	rt, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	hello := rt.Handle(ctx, Command{Version: 1, Kind: "hello", Hello: &Hello{
		Minimum: 1, Maximum: 1, Renderer: "uikit",
		Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable},
	}})
	if hello.Error != nil {
		t.Fatalf("hello failed: %+v", hello.Error)
	}
	opened := rt.Handle(ctx, Command{Version: 1, Connection: hello.Connection, Kind: "open", Route: route})
	if opened.Error != nil {
		t.Fatalf("open failed: %+v", opened.Error)
	}
	return rt, hello.Connection, opened
}

type invalidComposerCase struct {
	name           string
	view           *View
	composer       *Composer
	list           *List
	fileDropAction string
	screenActions  []Action
	actions        map[string]Handle
}

func runInvalidComposerCases(t *testing.T, defaultActions map[string]Handle, cases []invalidComposerCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			acts := tc.actions
			if acts == nil {
				acts = defaultActions
			}
			app := composerApp(t, "/", func(context.Context, Request) (Screen, error) {
				scr := Screen{Title: "Test", Composer: tc.composer, FileDropAction: tc.fileDropAction, Actions: tc.screenActions}
				switch {
				case tc.view != nil:
					scr.View = tc.view
				case tc.list != nil:
					scr.List = tc.list
				default:
					scr.Text = "Content"
				}
				return scr, nil
			}, acts)
			if _, err := app.Render(context.Background(), "/", nil); err == nil {
				t.Fatalf("expected validation failure for %s", tc.name)
			}
		})
	}
}

func TestComposerDefaultsAndInlineDispatch(t *testing.T) {
	var messages []string
	app, err := New("/chat/1", Route{
		Path: "/chat/{id}",
		Screen: func(_ context.Context, req Request) (Screen, error) {
			return Screen{
				Title: "Channel " + req.Params["id"], Text: strings.Join(messages, "\n") + " ",
				Composer: &Composer{Action: "send", Placeholder: "Message #general…", AutoScroll: true},
			}, nil
		},
		Actions: map[string]Handle{"send": func(_ context.Context, req Request) (Result, error) {
			body := strings.TrimSpace(req.Values["body"])
			if body == "" {
				return Result{}, &ActionError{Code: "validation", Message: "Empty message"}
			}
			messages = append(messages, body)
			return Result{Haptic: "success", Announcement: "Message sent"}, nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	screen, err := app.Render(ctx, "/chat/1", nil)
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}
	if screen.Composer == nil || screen.Composer.ValueKey != "body" || screen.Composer.SendLabel != "Send" || !screen.Composer.AutoScroll || screen.Composer.Placeholder != "Message #general…" {
		t.Fatalf("unexpected composer fields: %+v", screen.Composer)
	}
	resp, err := app.Dispatch(ctx, "/chat/1", "send", map[string]string{"body": "Hello inline"})
	if err != nil || resp.Navigation != nil || resp.Announcement != "Message sent" || resp.Haptic != "success" || len(messages) != 1 || messages[0] != "Hello inline" {
		t.Fatalf("unexpected dispatch: resp=%+v err=%v messages=%v", resp, err, messages)
	}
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

func TestComposerDraftKeyKeepsAnOpenInstanceOnItsOriginalTarget(t *testing.T) {
	for _, replacement := range []string{"another", "", "hidden"} {
		t.Run(replacement, func(t *testing.T) {
			key, delivered := "original", ""
			app := composerApp(t, "/messages", func(context.Context, Request) (Screen, error) {
				s := Screen{Title: "Messages", Text: "Messages"}
				if key != "hidden" {
					s.Composer = &Composer{Action: "post", DraftKey: key, Multiline: true}
				}
				return s, nil
			}, map[string]Handle{"post": func(_ context.Context, req Request) (Result, error) {
				delivered = req.ComposerDraftKey
				return Result{}, nil
			}})
			rt, conn, opened := openComposerRuntime(t, app, "/messages")
			cmd := Command{Connection: conn, Instance: opened.Instance}
			key = replacement
			for _, kind := range []string{"render-screen", "refresh-view", "render-media"} {
				cmd.Kind = kind
				if r := presentationCommand(t, rt, cmd); r.Error == nil || r.Error.Code != "conflict" || r.Screen != nil {
					t.Fatalf("%s changed draft owner: %+v", kind, r)
				}
			}
			cmd.Kind, cmd.RequestID, cmd.Action = "action", "submit", "post"
			cmd.Values = map[string]string{"body": "private", "draftKey": replacement}
			if r := presentationCommand(t, rt, cmd); r.Error == nil || r.Error.Code != "conflict" || delivered != "" {
				t.Fatalf("stale draft sent to %q: %+v", delivered, r)
			}
			key, cmd.RequestID = "original", "retry"
			if r := presentationCommand(t, rt, cmd); r.Error != nil || delivered != key {
				t.Fatalf("wrong draft %q: %+v", delivered, r)
			}
			// Legacy stateless DispatchJSON must verify composer draft ownership too.
			delivered = ""
			key = replacement
			if _, err := app.DispatchJSON(context.Background(), "/messages", "post", `{"body":"private","_gfw_composer_draft":"original"}`); err == nil || delivered != "" {
				t.Fatalf("legacy DispatchJSON sent stale draft to %q: err=%v", delivered, err)
			}
			if replacement != "" && replacement != "hidden" {
				if _, err := app.DispatchJSON(context.Background(), "/messages", "post", `{"body":"private"}`); err == nil || delivered != "" {
					t.Fatalf("legacy DispatchJSON accepted unverified keyed draft for %q: err=%v", delivered, err)
				}
			}
			key = "original"
			if _, err := app.DispatchJSON(context.Background(), "/messages", "post", `{"body":"private","_gfw_composer_draft":"original"}`); err != nil || delivered != "original" {
				t.Fatalf("legacy DispatchJSON failed with matching draft key: delivered=%q err=%v", delivered, err)
			}
		})
	}
}

func TestComposerCustomValueKeyAndRuntimeRoundTrip(t *testing.T) {
	var received string
	app := composerApp(t, "/chat", func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Chat", Text: "Messages", Composer: &Composer{Action: "post", ValueKey: "message", SendLabel: "Post"}}, nil
	}, map[string]Handle{"post": func(_ context.Context, req Request) (Result, error) {
		received = req.Values["message"]
		return Result{Haptic: "success", Announcement: "Posted"}, nil
	}})
	rt, conn, opened := openComposerRuntime(t, app, "/chat")
	if opened.Screen == nil || opened.Screen.Composer == nil {
		t.Fatalf("open missing composer: %+v", opened)
	}
	ctx := context.Background()
	if acted := rt.Handle(ctx, Command{Version: 1, Connection: conn, Instance: opened.Instance, Revision: opened.Revision, Kind: "action", RequestID: "req-1", Action: "post", Values: map[string]string{"message": "Hello via runtime"}}); acted.Error != nil {
		t.Fatalf("action failed: %+v", acted.Error)
	}
	completed := rt.Handle(ctx, Command{Version: 1, Connection: conn, Instance: opened.Instance, Revision: opened.Revision, Kind: "complete", RequestID: "req-1"})
	if completed.Error != nil || completed.Response == nil || received != "Hello via runtime" || completed.Response.Navigation != nil {
		t.Fatalf("complete failed: %+v received=%q", completed, received)
	}
}

func TestComposerDisabledRejectsDispatch(t *testing.T) {
	app := composerApp(t, "/chat", func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Read Only", Text: "Archived channel", Composer: &Composer{Action: "send", Disabled: true}}, nil
	}, map[string]Handle{"send": func(context.Context, Request) (Result, error) {
		t.Fatal("disabled composer action must not run")
		return Result{}, nil
	}})
	if _, err := app.Dispatch(context.Background(), "/chat", "send", map[string]string{"body": "blocked"}); err == nil || !errors.Is(err, ErrUnknownAction) {
		t.Fatalf("expected disabled composer to reject dispatch with ErrUnknownAction, got %v", err)
	}
}

func TestComposerValidation(t *testing.T) {
	noop := func(context.Context, Request) (Result, error) { return Result{}, nil }
	send := map[string]Handle{"send": noop}
	runInvalidComposerCases(t, send, []invalidComposerCase{
		{name: "empty action", composer: &Composer{Action: ""}},
		{name: "unregistered action", composer: &Composer{Action: "missing"}},
		{name: "invalid action token", composer: &Composer{Action: "bad action"}},
		{name: "reserved value key row", composer: &Composer{Action: "send", ValueKey: "row"}},
		{name: "reserved value key _csrf", composer: &Composer{Action: "send", ValueKey: "_csrf"}},
		{name: "reserved value key _gfw_selection", composer: &Composer{Action: "send", ValueKey: "_gfw_selection"}},
		{name: "reserved composer edit value key", composer: &Composer{Action: "send", ValueKey: ComposerEditValueKey}},
		{name: "reserved composer draft value key", composer: &Composer{Action: "send", ValueKey: ComposerDraftValueKey}},
		{name: "invalid value key token", composer: &Composer{Action: "send", ValueKey: "bad key"}},
		{name: "persist without key", composer: &Composer{Action: "send", Multiline: true, PersistDraft: true}},
		{name: "single line draft", composer: &Composer{Action: "send", DraftKey: "room", PersistDraft: true}},
		{name: "invalid initial text", composer: &Composer{Action: "send", Multiline: true, InitialText: "bad\x00"}},
		{name: "long initial text", composer: &Composer{Action: "send", Multiline: true, InitialText: "🙂🙂", MaxLength: 1}},
		{name: "invalid draft key", composer: &Composer{Action: "send", DraftKey: "bad key"}},
		{name: "control char in placeholder", composer: &Composer{Action: "send", Placeholder: "Line1\nLine2"}},
		{name: "control char in send label", composer: &Composer{Action: "send", SendLabel: "Send\nNow"}},
		{name: "conflicts with list reorder action", composer: &Composer{Action: "move"}, list: &List{ReorderAction: "move"}, actions: map[string]Handle{"move": noop}},
		{name: "conflicts with file drop action", composer: &Composer{Action: "drop"}, fileDropAction: "drop", screenActions: []Action{{ID: "drop", Label: "Drop"}}, actions: map[string]Handle{"drop": noop}},
	})
}

func TestComposerMaxLength(t *testing.T) {
	var received []string
	newApp := func(maxLength int) *App {
		return composerApp(t, "/chat", func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Chat", Text: "Messages", Composer: &Composer{Action: "send", MaxLength: maxLength}}, nil
		}, map[string]Handle{"send": func(_ context.Context, req Request) (Result, error) {
			received = append(received, req.Values["body"])
			return Result{}, nil
		}})
	}
	ctx := context.Background()
	screen, err := newApp(0).Render(ctx, "/chat", nil)
	if err != nil || screen.Composer.MaxLength != DefaultComposerMaxLength {
		t.Fatalf("default MaxLength: err=%v got=%+v", err, screen.Composer)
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

func TestComposerActionCommits(t *testing.T) {
	app := composerApp(t, "/chat", func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Chat", Text: "Messages", Composer: &Composer{Action: "send"}}, nil
	}, map[string]Handle{"send": func(context.Context, Request) (Result, error) { return Result{}, errors.New("store unavailable") }})
	rt, conn, opened := openComposerRuntime(t, app, "/chat")
	acted := rt.Handle(context.Background(), Command{Version: 1, Connection: conn, Instance: opened.Instance, Revision: opened.Revision, Kind: "action", RequestID: "req-1", Action: "send", Values: map[string]string{"body": "Hello"}})
	if acted.Error == nil || acted.Error.Code != "unknown" {
		t.Fatalf("a failed composer send must have an unknown outcome, got %+v", acted.Error)
	}
}

func TestComposerMultilineAndAccessoryActions(t *testing.T) {
	var sent []string
	var attached, dictated int
	app := composerApp(t, "/chat", func(context.Context, Request) (Screen, error) {
		return Screen{
			Title: "Chat", Text: "Welcome",
			Composer: &Composer{
				Action: "send", Placeholder: "Ask anything", AutoScroll: true, Multiline: true, MaxLength: 40,
				LeadingActions:  []ComposerAction{{ID: "attach", Label: "Attach", Icon: IconFile}, {ID: "disabled_lead", Label: "Locked", Icon: IconPhoto, Disabled: true}},
				TrailingActions: []ComposerAction{{ID: "voice", Label: "Voice input", Icon: IconAudio}},
			},
		}, nil
	}, map[string]Handle{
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
	})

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
	if comp == nil || !comp.Multiline || len(comp.LeadingActions) != 2 || len(comp.TrailingActions) != 1 ||
		comp.LeadingActions[0].ID != "attach" || comp.LeadingActions[0].Icon != IconFile || !comp.LeadingActions[1].Disabled ||
		comp.TrailingActions[0].ID != "voice" || comp.TrailingActions[0].Icon != IconAudio {
		t.Fatalf("unexpected decoded multiline composer: %+v", comp)
	}

	multilineBody := "Line one\nLine two\nLine three"
	if _, err := app.Dispatch(ctx, "/chat", "send", map[string]string{"body": multilineBody}); err != nil || len(sent) != 1 || sent[0] != multilineBody {
		t.Fatalf("multiline dispatch failed: err=%v sent=%q", err, sent)
	}
	for _, blank := range []map[string]string{{"body": ""}, {"body": "   \n\t\n  "}, {}} {
		_, err := app.Dispatch(ctx, "/chat", "send", blank)
		var failure *ActionError
		if !errors.As(err, &failure) || failure.Code != "validation" || failure.Fields["body"] == "" {
			t.Fatalf("blank multiline body %v must fail validation on body, got %v", blank, err)
		}
	}
	if _, err := app.Dispatch(ctx, "/chat", "send", map[string]string{"body": strings.Repeat("a\n", 21)}); err == nil {
		t.Fatal("over-long multiline text must fail validation")
	}
	if resp, err := app.Dispatch(ctx, "/chat", "attach", nil); err != nil || resp.Announcement != "Attached" {
		t.Fatalf("attach dispatch failed: resp=%+v err=%v", resp, err)
	}
	if resp, err := app.Dispatch(ctx, "/chat", "voice", nil); err != nil || resp.Announcement != "Listening" {
		t.Fatalf("voice dispatch failed: resp=%+v err=%v", resp, err)
	}
	if attached != 1 || dictated != 1 {
		t.Fatalf("attached=%d dictated=%d, want 1, 1", attached, dictated)
	}
	if _, err := app.Dispatch(ctx, "/chat", "disabled_lead", nil); err == nil || !errors.Is(err, ErrUnknownAction) {
		t.Fatalf("expected ErrUnknownAction for disabled leading action, got %v", err)
	}

	disabledApp := composerApp(t, "/chat", func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Archived", Text: "Closed", Composer: &Composer{Action: "send", Disabled: true, LeadingActions: []ComposerAction{{ID: "attach", Label: "Attach", Icon: IconFile}}}}, nil
	}, map[string]Handle{
		"send":   func(context.Context, Request) (Result, error) { return Result{}, nil },
		"attach": func(context.Context, Request) (Result, error) { t.Fatal("must not run"); return Result{}, nil },
	})
	if _, err := disabledApp.Dispatch(ctx, "/chat", "attach", nil); err == nil || !errors.Is(err, ErrUnknownAction) {
		t.Fatalf("expected ErrUnknownAction when whole composer is disabled, got %v", err)
	}
}

func TestComposerAccessoryValidation(t *testing.T) {
	noop := func(context.Context, Request) (Result, error) { return Result{}, nil }
	base := map[string]Handle{"send": noop, "a1": noop, "a2": noop, "a3": noop, "a4": noop, "move": noop, "drop": noop}
	four := []ComposerAction{{ID: "a1", Label: "One"}, {ID: "a2", Label: "Two"}, {ID: "a3", Label: "Three"}, {ID: "a4", Label: "Four"}}
	runInvalidComposerCases(t, base, []invalidComposerCase{
		{name: "too many leading actions", composer: &Composer{Action: "send", LeadingActions: four}},
		{name: "too many trailing actions", composer: &Composer{Action: "send", TrailingActions: four}},
		{name: "invalid action id token", composer: &Composer{Action: "send", LeadingActions: []ComposerAction{{ID: "bad id", Label: "Attach"}}}},
		{name: "undeclared action id", composer: &Composer{Action: "send", TrailingActions: []ComposerAction{{ID: "undeclared", Label: "Voice"}}}},
		{name: "duplicates composer send action", composer: &Composer{Action: "send", LeadingActions: []ComposerAction{{ID: "send", Label: "Attach"}}}},
		{name: "duplicates across leading and trailing", composer: &Composer{Action: "send", LeadingActions: []ComposerAction{{ID: "a1", Label: "Attach"}}, TrailingActions: []ComposerAction{{ID: "a1", Label: "Voice"}}}},
		{name: "empty action label", composer: &Composer{Action: "send", LeadingActions: []ComposerAction{{ID: "a1", Label: "   "}}}},
		{name: "overlong action label", composer: &Composer{Action: "send", LeadingActions: []ComposerAction{{ID: "a1", Label: strings.Repeat("x", 65)}}}},
		{name: "control char in action label", composer: &Composer{Action: "send", TrailingActions: []ComposerAction{{ID: "a1", Label: "Voice\nInput"}}}},
		{name: "unknown icon", composer: &Composer{Action: "send", LeadingActions: []ComposerAction{{ID: "a1", Label: "Attach", Icon: "not-a-real-icon"}}}},
		{name: "conflicts with list reorder action", composer: &Composer{Action: "send", LeadingActions: []ComposerAction{{ID: "move", Label: "Move"}}}, list: &List{ReorderAction: "move"}},
		{name: "conflicts with file drop action", composer: &Composer{Action: "send", TrailingActions: []ComposerAction{{ID: "drop", Label: "Drop"}}}, fileDropAction: "drop", screenActions: []Action{{ID: "drop", Label: "Drop"}}},
	})
}

func TestComposerHeaderAndTriggersRoundTripAndAdmission(t *testing.T) {
	var events []string
	var lastValues map[string]string
	headerView := HStack(8, TextNode("Replying to message", nil), View{Kind: ViewButton, Label: "Open", Destination: "/item/1"}, ButtonNode("Dismiss", "clear_quote", nil).WithID("clear_quote_btn"))
	triggers := []ComposerTrigger{
		{
			Prefix: "@", Label: "Recipients", Presentation: "popover", QueryAction: "search_recipients",
			Items: []ComposerTriggerItem{
				{ID: "u1", Label: "Alice Chen", Subtitle: "Design", Badge: "lead", Icon: IconInfo, Tint: "#3B82F6", Keywords: "alice design", InsertText: "<@u1>", TokenLabel: "@Alice"},
				{ID: "u2", Label: "Invite member", Action: "invite_member", Values: map[string]string{"role": "editor"}},
			},
		},
		{Prefix: "[[", Label: "Documents", Presentation: "sheet", Items: []ComposerTriggerItem{{ID: "doc_1", Label: "Launch Plan", InsertText: "[[doc_1]]", TokenLabel: "Launch Plan", Tint: "#10B981"}}},
		{Prefix: "/", Label: "Quick command", Presentation: "action", Action: "open_commands"},
	}

	app := composerApp(t, "/chat", func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Chat", Text: "Welcome", Composer: &Composer{Action: "send", Multiline: true, Header: &headerView, Triggers: triggers}}, nil
	}, map[string]Handle{
		"send": func(_ context.Context, req Request) (Result, error) {
			events = append(events, "send:"+req.Values["body"])
			return Result{}, nil
		},
		"clear_quote": func(_ context.Context, req Request) (Result, error) {
			events, lastValues = append(events, "clear_quote"), req.Values
			return Result{Announcement: "Cleared"}, nil
		},
		"search_recipients": func(_ context.Context, req Request) (Result, error) {
			events, lastValues = append(events, "query:"+req.Values["trigger"]+":"+req.Values["query"]), req.Values
			return Result{}, nil
		},
		"invite_member": func(_ context.Context, req Request) (Result, error) {
			events, lastValues = append(events, "invite:"+req.Values["role"]+":"+req.Values["itemId"]), req.Values
			return Result{}, nil
		},
		"open_commands": func(_ context.Context, req Request) (Result, error) {
			events, lastValues = append(events, "cmd:"+req.Values["trigger"]), req.Values
			return Result{}, nil
		},
	}, Route{Path: "/item/{id}", Screen: func(_ context.Context, req Request) (Screen, error) {
		return Screen{Title: "Item " + req.Params["id"], Text: "Details"}, nil
	}})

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
	if comp == nil || comp.Header == nil || len(comp.Header.Children) != 3 ||
		len(comp.Triggers) != 3 || comp.Triggers[0].Prefix != "@" || comp.Triggers[1].Prefix != "[[" || comp.Triggers[2].Prefix != "/" ||
		comp.Triggers[0].Items[0].TokenLabel != "@Alice" || comp.Triggers[0].Items[0].InsertText != "<@u1>" || comp.Triggers[0].Items[0].Tint != "#3B82F6" {
		t.Fatalf("unexpected decoded composer: %+v", comp)
	}

	screen, err := app.Render(ctx, "/chat", nil)
	if err != nil {
		t.Fatal(err)
	}
	triggers[0].Items[1].Values["role"] = "mutated"
	headerView.Children[0].Text = "mutated"
	if screen.Composer.Triggers[0].Items[1].Values["role"] != "editor" || screen.Composer.Header.Children[0].Text != "Replying to message" {
		t.Fatal("composer trigger/header was not deep-cloned")
	}

	for _, call := range []struct {
		act  string
		vals map[string]string
	}{
		{"clear_quote", nil},
		{"search_recipients", map[string]string{"trigger": "@", "query": "al"}},
		{"invite_member", map[string]string{"role": "editor", "trigger": "@", "itemId": "u2"}},
		{"open_commands", map[string]string{"trigger": "/"}},
	} {
		if _, err := app.Dispatch(ctx, "/chat", call.act, call.vals); err != nil {
			t.Fatalf("%s failed: %v", call.act, err)
		}
	}
	if got := strings.Join(events, ","); got != "clear_quote,query:@:al,invite:editor:u2,cmd:/" {
		t.Fatalf("unexpected events: %s (lastValues=%v)", got, lastValues)
	}

	makeCompScreen := func(disabled bool) func(context.Context, Request) (Screen, error) {
		return func(context.Context, Request) (Screen, error) {
			hdr := HStack(4, ButtonNode("Clear", "clear_quote", nil))
			return Screen{Title: "Chat", Text: "Hi", Composer: &Composer{
				Action: "send", Disabled: disabled, Header: &hdr,
				Triggers: []ComposerTrigger{
					{Prefix: "@", QueryAction: "search_q", Items: []ComposerTriggerItem{{ID: "i1", Label: "One", Action: "item_act"}}},
					{Prefix: "/", Presentation: "action", Action: "slash_act"},
				},
			}}, nil
		}
	}
	boom := func(context.Context, Request) (Result, error) { return Result{}, errors.New("boom") }
	errApp := composerApp(t, "/chat", makeCompScreen(false), map[string]Handle{
		"send":        func(context.Context, Request) (Result, error) { return Result{}, nil },
		"clear_quote": boom, "search_q": boom, "item_act": boom, "slash_act": boom,
	})
	rt, conn, opened := openComposerRuntime(t, errApp, "/chat")
	for i, act := range []string{"clear_quote", "search_q", "item_act", "slash_act"} {
		acted := rt.Handle(ctx, Command{Version: 1, Connection: conn, Instance: opened.Instance, Revision: opened.Revision, Kind: "action", RequestID: fmt.Sprintf("r-%s-%d", act, i), Action: act})
		if acted.Error == nil || acted.Error.Code == "unknown" {
			t.Fatalf("non-committing composer action %q must not report unknown commit outcome, got %+v", act, acted.Error)
		}
	}

	mustNotRun := func(context.Context, Request) (Result, error) { t.Fatal("must not run"); return Result{}, nil }
	disabledApp := composerApp(t, "/chat", makeCompScreen(true), map[string]Handle{
		"send": mustNotRun, "clear_quote": mustNotRun, "search_q": mustNotRun, "item_act": mustNotRun, "slash_act": mustNotRun,
	})
	for _, act := range []string{"clear_quote", "search_q", "item_act", "slash_act"} {
		if _, err := disabledApp.Dispatch(ctx, "/chat", act, nil); err == nil || !errors.Is(err, ErrUnknownAction) {
			t.Fatalf("disabled composer must refuse %q with ErrUnknownAction, got %v", act, err)
		}
	}
}

func TestComposerHeaderAndTriggersValidation(t *testing.T) {
	noop := func(context.Context, Request) (Result, error) { return Result{}, nil }
	base := map[string]Handle{"send": noop, "a1": noop, "q1": noop, "move": noop, "drop": noop}
	makeItems := func(n int) []ComposerTriggerItem {
		out := make([]ComposerTriggerItem, n)
		for i := range n {
			out[i] = ComposerTriggerItem{ID: fmt.Sprintf("i_%d", i), Label: "Item"}
		}
		return out
	}
	invalidHeaderView := View{Kind: "not-a-real-kind"}
	headerSendCollision := HStack(4, ButtonNode("Bad", "send", nil))
	headerReorderCollision := HStack(4, ButtonNode("Bad", "move", nil))
	headerDropCollision := HStack(4, ButtonNode("Bad", "drop", nil))
	headerBadDest := HStack(4, View{Kind: ViewButton, Label: "Broken", Destination: "/does-not-exist"})
	prefixes := []string{"@", "#", "/", ":", "$", "!", "+", "~", "?"}
	tooManyTriggers := make([]ComposerTrigger, MaxComposerTriggers+1)
	for i := range tooManyTriggers {
		tooManyTriggers[i] = ComposerTrigger{Prefix: prefixes[i]}
	}
	tooManyValues := map[string]string{}
	for i := range maxActionValueKeys + 1 {
		tooManyValues["k"+string(rune('a'+i))] = "v"
	}
	bigViewChildren := slices.Repeat([]View{TextNode("x", nil)}, maxViewNodes-2)
	bigScreenView := VStack(0, bigViewChildren...)
	twoNodeHeader := HStack(0, TextNode("overflow", nil))
	trig := func(t ComposerTrigger) *Composer { return &Composer{Action: "send", Triggers: []ComposerTrigger{t}} }
	item := func(it ComposerTriggerItem) *Composer {
		return trig(ComposerTrigger{Prefix: "@", Items: []ComposerTriggerItem{it}})
	}

	runInvalidComposerCases(t, base, []invalidComposerCase{
		{name: "invalid header view", composer: &Composer{Action: "send", Header: &invalidHeaderView}},
		{name: "header action collides with composer action", composer: &Composer{Action: "send", Header: &headerSendCollision}},
		{name: "header action collides with list reorder", composer: &Composer{Action: "send", Header: &headerReorderCollision}, list: &List{ReorderAction: "move"}},
		{name: "header action collides with file drop", composer: &Composer{Action: "send", Header: &headerDropCollision}, fileDropAction: "drop", screenActions: []Action{{ID: "drop", Label: "Drop"}}},
		{name: "header invalid destination", composer: &Composer{Action: "send", Header: &headerBadDest}},
		{name: "combined view and composer header exceeds node budget", view: &bigScreenView, composer: &Composer{Action: "send", Header: &twoNodeHeader}},
		{name: "too many triggers", composer: &Composer{Action: "send", Triggers: tooManyTriggers}},
		{name: "empty trigger prefix", composer: trig(ComposerTrigger{Prefix: ""})},
		{name: "whitespace in trigger prefix", composer: trig(ComposerTrigger{Prefix: "@ "})},
		{name: "overlong trigger prefix", composer: trig(ComposerTrigger{Prefix: "[[["})},
		{name: "non-ascii trigger prefix", composer: trig(ComposerTrigger{Prefix: "é"})},
		{name: "duplicate trigger prefix", composer: &Composer{Action: "send", Triggers: []ComposerTrigger{{Prefix: "@"}, {Prefix: "@"}}}},
		{name: "overlong trigger label", composer: trig(ComposerTrigger{Prefix: "@", Label: strings.Repeat("a", 65)})},
		{name: "unsupported trigger presentation", composer: trig(ComposerTrigger{Prefix: "@", Presentation: "dialog"})},
		{name: "action presentation requires action", composer: trig(ComposerTrigger{Prefix: "/", Presentation: "action"})},
		{name: "undeclared trigger action", composer: trig(ComposerTrigger{Prefix: "/", Presentation: "action", Action: "missing"})},
		{name: "trigger action collides with composer action", composer: trig(ComposerTrigger{Prefix: "/", Presentation: "action", Action: "send"})},
		{name: "trigger queryAction collides with reorder action", composer: trig(ComposerTrigger{Prefix: "@", QueryAction: "move"}), list: &List{ReorderAction: "move"}},
		{name: "trigger item action collides with file drop action", composer: item(ComposerTriggerItem{ID: "i1", Label: "One", Action: "drop"}), fileDropAction: "drop", screenActions: []Action{{ID: "drop", Label: "Drop"}}},
		{name: "too many items on one trigger", composer: trig(ComposerTrigger{Prefix: "@", Items: makeItems(MaxComposerTriggerItems + 1)})},
		{name: "too many total items across triggers", composer: &Composer{Action: "send", Triggers: []ComposerTrigger{{Prefix: "@", Items: makeItems(MaxComposerTriggerItems)}, {Prefix: "#", Items: makeItems(MaxComposerTriggerItems)}, {Prefix: ":", Items: makeItems(1)}}}},
		{name: "duplicate item id", composer: trig(ComposerTrigger{Prefix: "@", Items: []ComposerTriggerItem{{ID: "dup", Label: "A"}, {ID: "dup", Label: "B"}}})},
		{name: "invalid item id token", composer: item(ComposerTriggerItem{ID: "bad id", Label: "A"})},
		{name: "empty item label", composer: item(ComposerTriggerItem{ID: "i1", Label: "  "})},
		{name: "overlong item subtitle", composer: item(ComposerTriggerItem{ID: "i1", Label: "A", Subtitle: strings.Repeat("s", 161)})},
		{name: "overlong item badge", composer: item(ComposerTriggerItem{ID: "i1", Label: "A", Badge: strings.Repeat("b", 33)})},
		{name: "unknown item icon", composer: item(ComposerTriggerItem{ID: "i1", Label: "A", Icon: "bogus"})},
		{name: "invalid item tint alpha hex", composer: item(ComposerTriggerItem{ID: "i1", Label: "A", Tint: "#11223344"})},
		{name: "invalid item tint name", composer: item(ComposerTriggerItem{ID: "i1", Label: "A", Tint: "blue"})},
		{name: "overlong item keywords", composer: item(ComposerTriggerItem{ID: "i1", Label: "A", Keywords: strings.Repeat("k", 161)})},
		{name: "overlong item insertText", composer: item(ComposerTriggerItem{ID: "i1", Label: "A", InsertText: strings.Repeat("t", 513)})},
		{name: "overlong item tokenLabel", composer: item(ComposerTriggerItem{ID: "i1", Label: "A", TokenLabel: strings.Repeat("p", 97)})},
		{name: "reserved key in item values", composer: item(ComposerTriggerItem{ID: "i1", Label: "A", Action: "a1", Values: map[string]string{"row": "1"}})},
		{name: "too many item values", composer: item(ComposerTriggerItem{ID: "i1", Label: "A", Action: "a1", Values: tooManyValues})},
	})
}

func TestComposerIconAddDictationMenuAndInsert(t *testing.T) {
	t.Parallel()
	noop := func(context.Context, Request) (Result, error) { return Result{}, nil }
	app := composerApp(t, "/", func(context.Context, Request) (Screen, error) {
		return Screen{
			Title: "Chat", Text: "Messages",
			Composer: &Composer{
				Action: "send", Multiline: true,
				LeadingActions: []ComposerAction{{
					ID: "add_menu", Label: "Add", Icon: IconAdd,
					Menu: []ComposerMenuItem{
						{ID: "pick_file", Label: "Attach File", Icon: IconFile, Action: "attach_file", Values: map[string]string{"kind": "file"}},
						{ID: "link_issue", Label: "Link Issue", ActivateTrigger: "#"},
						{ID: "disabled_item", Label: "Disabled", Action: "disabled_act", Disabled: true},
					},
				}},
				TrailingActions: []ComposerAction{{ID: "dictate", Label: "Dictate", Icon: IconAudio, Dictate: &ComposerDictation{}}},
				Triggers:        []ComposerTrigger{{Prefix: "#", Label: "Issues", Items: []ComposerTriggerItem{{ID: "t1", Label: "ENG-42", InsertText: "[ENG-42](/task/ENG-42)", TokenLabel: "#ENG-42", Tint: "#10B981"}}}},
			},
		}, nil
	}, map[string]Handle{
		"send": noop, "disabled_act": noop,
		"attach_file": func(_ context.Context, req Request) (Result, error) {
			return Result{Announcement: "Attached " + req.Values["kind"], ComposerInsert: &ComposerInsert{Text: "[spec.pdf](/files/7)", TokenLabel: "spec.pdf", Tint: "#6366F1"}}, nil
		},
	})
	ctx := context.Background()
	screen, err := app.Render(ctx, "/", nil)
	if err != nil || screen.Composer == nil || screen.Composer.LeadingActions[0].Icon != IconAdd ||
		screen.Composer.TrailingActions[0].Dictate == nil || screen.Composer.TrailingActions[0].Dictate.Policy != "preferOnDevice" {
		t.Fatalf("unexpected render: err=%v comp=%#v", err, screen.Composer)
	}
	resp, err := app.Dispatch(ctx, "/", "attach_file", map[string]string{"kind": "file"})
	if err != nil || resp.ComposerInsert == nil || resp.ComposerInsert.Text != "[spec.pdf](/files/7)" || resp.ComposerInsert.TokenLabel != "spec.pdf" || resp.ComposerInsert.Tint != "#6366F1" {
		t.Fatalf("unexpected ComposerInsert: err=%v ins=%#v", err, resp.ComposerInsert)
	}
	for _, blocked := range []string{"dictate", "add_menu", "disabled_act"} {
		if _, err := app.Dispatch(ctx, "/", blocked, nil); err == nil {
			t.Fatalf("expected action %q to be refused", blocked)
		}
	}

	badApp := composerApp(t, "/", func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Bad", Text: "x", Composer: &Composer{Action: "send", LeadingActions: []ComposerAction{{ID: "bad", Label: "Bad"}}}}, nil
	}, map[string]Handle{
		"send": noop,
		"bad": func(context.Context, Request) (Result, error) {
			return Result{ComposerInsert: &ComposerInsert{Text: "hi", Tint: "not-hex"}}, nil
		},
	})
	if _, err := badApp.Dispatch(ctx, "/", "bad", nil); err == nil {
		t.Fatal("expected invalid ComposerInsert tint to fail")
	}

	runInvalidComposerCases(t, map[string]Handle{"send": noop, "attach_file": noop}, []invalidComposerCase{
		{name: "dictate and menu conflict", composer: &Composer{Action: "send", LeadingActions: []ComposerAction{{ID: "both", Label: "Both", Dictate: &ComposerDictation{}, Menu: []ComposerMenuItem{{ID: "m1", Label: "Item", Action: "attach_file"}}}}}},
		{name: "unknown activateTrigger on action", composer: &Composer{Action: "send", LeadingActions: []ComposerAction{{ID: "trig", Label: "Trig", ActivateTrigger: "#"}}}},
		{name: "menu item with both action and trigger", composer: &Composer{Action: "send", Triggers: []ComposerTrigger{{Prefix: "#"}}, LeadingActions: []ComposerAction{{ID: "m", Label: "Menu", Menu: []ComposerMenuItem{{ID: "x", Label: "X", Action: "attach_file", ActivateTrigger: "#"}}}}}},
		{name: "menu item with neither action nor trigger", composer: &Composer{Action: "send", LeadingActions: []ComposerAction{{ID: "m", Label: "Menu", Menu: []ComposerMenuItem{{ID: "x", Label: "X"}}}}}},
		{name: "invalid dictation policy", composer: &Composer{Action: "send", TrailingActions: []ComposerAction{{ID: "d", Label: "Dictate", Dictate: &ComposerDictation{Policy: "bogus"}}}}},
	})
}

func TestComposerImagePaste(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	paste := &ComposerImagePaste{Action: "attach", Values: map[string]string{"target": "one"}}
	composer := &Composer{Action: "send", Multiline: true, ImagePaste: paste}
	var calls int
	app := composerApp(t, "/", func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Chat", Text: "Messages", Composer: composer}, nil
	}, map[string]Handle{
		"send": func(context.Context, Request) (Result, error) { t.Fatal("paste sent the draft"); return Result{}, nil },
		"attach": func(_ context.Context, req Request) (Result, error) {
			calls++
			return Result{Announcement: req.Values["target"]}, nil
		},
	})
	if _, err := app.Dispatch(ctx, "/", "attach", nil); !errors.Is(err, ErrUnknownAction) {
		t.Fatalf("legacy dispatch without negotiation: %v", err)
	}
	fallback := clipHello("uikit", "read-files")
	fallback.Capabilities[CapabilityClipboard] = SupportFallback
	for _, tc := range []struct {
		name     string
		hello    *Hello
		disabled bool
		edit     *ComposerEdit
		enabled  bool
	}{
		{name: "no operation", hello: clipHello("uikit")},
		{name: "other operation", hello: clipHello("uikit", "read-image")},
		{name: "fallback", hello: fallback},
		{name: "other renderer", hello: clipHello("android", "read-files")},
		{name: "disabled", hello: clipHello("uikit", "read-files"), disabled: true},
		{name: "editing", hello: clipHello("uikit", "read-files"), edit: &ComposerEdit{ID: "m1"}},
		{name: "enabled", hello: clipHello("uikit", "read-files"), enabled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			composer.Disabled, composer.Edit = tc.disabled, tc.edit
			rt, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			conn := connectServiceFixture(t, rt, tc.hello)
			open := rt.Handle(ctx, Command{Version: 1, Kind: "open", Connection: conn, Route: "/"})
			if open.Error != nil || open.Screen == nil || open.Screen.Composer == nil {
				t.Fatalf("open: %+v", open)
			}
			c := open.Screen.Composer
			if (c.ImagePaste != nil) != tc.enabled || len(c.LeadingActions)+len(c.TrailingActions) != 0 || composer.ImagePaste != paste {
				t.Fatalf("unexpected image paste or accessory: %+v", c)
			}
			cmd := Command{Kind: "action", Connection: conn, Instance: open.Instance, RequestID: "p1", Action: "attach", Values: paste.Values}
			reply := serviceCommand(t, ctx, rt, cmd)
			if !tc.enabled {
				assertRefusedCode(t, reply, "invalid_request", "unavailable paste")
				return
			}
			if reply.Error != nil || reply.Response == nil || reply.Response.Announcement != "one" {
				t.Fatalf("paste: %+v", reply)
			}
			if action, err := availableAction(*open.Screen, "attach", paste.Values); err != nil || action.Commit {
				t.Fatalf("paste must be noncommitting: %+v, %v", action, err)
			}
			c.ImagePaste.Action, c.ImagePaste.Values["target"] = "changed", "two"
			if paste.Action != "attach" || paste.Values["target"] != "one" {
				t.Fatal("rendered paste shares the app's configuration")
			}
		})
	}
	if calls != 1 {
		t.Fatalf("paste dispatched %d times", calls)
	}
}

func TestComposerImagePasteValidation(t *testing.T) {
	noop := func(context.Context, Request) (Result, error) { return Result{}, nil }
	paste := func(action string, values map[string]string) *Composer {
		return &Composer{Action: "send", Multiline: true, ImagePaste: &ComposerImagePaste{Action: action, Values: values}}
	}
	runInvalidComposerCases(t, map[string]Handle{"send": noop, "attach": noop}, []invalidComposerCase{
		{name: "single line", composer: &Composer{Action: "send", ImagePaste: &ComposerImagePaste{Action: "attach"}}},
		{name: "empty", composer: paste("", nil)},
		{name: "undeclared", composer: paste("unknown", nil)},
		{name: "send", composer: paste("send", nil)},
		{name: "commit", composer: paste("attach", nil), screenActions: []Action{{ID: "attach", Label: "Save", Commit: true}}},
		{name: "reorder", composer: paste("attach", nil), list: &List{ReorderAction: "attach"}},
		{name: "file drop", composer: paste("attach", nil), fileDropAction: "attach", screenActions: []Action{{ID: "attach", Label: "Drop"}}},
		{name: "reserved", composer: paste("attach", map[string]string{"row": "1"})},
		{name: "invalid UTF-8", composer: paste("attach", map[string]string{"id": "\xff"})},
		{name: "long value", composer: paste("attach", map[string]string{"id": strings.Repeat("a", 513)})},
	})
}

func TestComposerEditAndAllowEmpty(t *testing.T) {
	t.Parallel()
	composer := Composer{Action: "send", Multiline: true}
	var got []string
	var editID string
	app := composerApp(t, "/", func(context.Context, Request) (Screen, error) {
		c := composer
		return Screen{Title: "Chat", Text: "Messages", Composer: &c}, nil
	}, map[string]Handle{"send": func(_ context.Context, req Request) (Result, error) {
		got, editID = append(got, req.Values["body"]), req.Values[ComposerEditValueKey]
		return Result{}, nil
	}})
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
	if err != nil || screen.Composer.Edit.Text() != "See [spec.pdf](/files/9)\n" {
		t.Fatalf("render/text: err=%v text=%q", err, screen.Composer.Edit.Text())
	}
	screen.Composer.Edit.Content[0].Text = "changed"
	if composer.Edit.Content[0].Text != "See " {
		t.Fatal("the rendered screen shares the app's content")
	}
	for _, values := range []map[string]string{{"body": "no identity"}, {"body": "stale edit", ComposerEditValueKey: "m5"}} {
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

func TestComposerPersistence(t *testing.T) {
	store, err := behavior.NewFileDraftStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	room := "a"
	app := composerApp(t, "/chat", func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Chat", Text: "Welcome", Composer: &Composer{Action: "send", Multiline: true, MaxLength: 8, InitialText: "seed", DraftKey: room, PersistDraft: true}}, nil
	}, map[string]Handle{"send": func(context.Context, Request) (Result, error) { t.Fatal("draft dispatched send"); return Result{}, nil }})
	rt, err := NewRuntime(app, RuntimeOptions{Drafts: store})
	if err != nil {
		t.Fatal(err)
	}
	hello := serviceHello("uikit")
	hello.Capabilities[CapabilityDrafts] = SupportAvailable
	hello.Operations = map[Capability][]string{CapabilityDrafts: {"composer"}}
	conn := connectServiceFixture(t, rt, hello)
	open := func(want string) string {
		t.Helper()
		r := presentationCommand(t, rt, Command{Connection: conn, Kind: "open", Route: "/chat"})
		if r.Error != nil || !r.Screen.Composer.PersistDraft || r.Screen.Composer.InitialText != want {
			t.Fatalf("open %q: %+v, want %q", room, r, want)
		}
		return r.Instance
	}
	save := func(id string, rev uint64, values map[string]string, want string) {
		t.Helper()
		r := presentationCommand(t, rt, Command{Connection: conn, Instance: id, Kind: "composer-draft", Revision: rev, Values: values})
		code := ""
		if r.Error != nil {
			code = r.Error.Code
		}
		if r.Editor != nil || r.Screen != nil || r.Response != nil || code != want {
			t.Fatalf("checkpoint %d: %+v, want %q", rev, r, want)
		}
	}
	first := open("seed")
	text := "  🐈\nHi\t "
	save(first, 2, map[string]string{"text": text}, "")
	save(first, 1, map[string]string{"text": ""}, "stale")
	save(first, 3, map[string]string{"text": "too long!"}, "invalid_request")
	save(first, 3, map[string]string{"text": "x", "key": "b"}, "invalid_request")
	save(first, 3, nil, "invalid_request")
	if r := presentationCommand(t, rt, Command{Connection: conn, Instance: first, Kind: "render-screen"}); r.Error != nil || r.Screen.Composer.InitialText != "seed" {
		t.Fatalf("refresh should not read back draft contents: %+v", r)
	}
	room = "b"
	other := open("seed")
	save(other, 1, map[string]string{"text": "other"}, "")
	room = "a"
	second := open(text)
	save(second, 1, map[string]string{"text": "new"}, "")
	save(first, 4, map[string]string{"text": ""}, "draft")
	save(first, 5, map[string]string{"text": "old"}, "draft")
	open("new")
	refresh := presentationCommand(t, rt, Command{Connection: conn, Kind: "open", Route: "/chat", ComposerSource: second})
	if refresh.Error != nil || refresh.Instance == second {
		t.Fatalf("refresh: %+v", refresh)
	}
	save(second, 2, map[string]string{"text": "late"}, "")
	save(refresh.Instance, 3, map[string]string{"text": "next"}, "")
	save(second, 3, map[string]string{"text": ""}, "stale")
	open("next")
	save(refresh.Instance, 4, map[string]string{"text": ""}, "")
	open("seed")
	room = "b"
	open("other")
	hello.Operations = nil
	conn = connectServiceFixture(t, rt, hello)
	r := presentationCommand(t, rt, Command{Connection: conn, Kind: "open", Route: "/chat"})
	if r.Error != nil || r.Screen.Composer.PersistDraft || r.Screen.Composer.InitialText != "seed" {
		t.Fatalf("unnegotiated draft: %+v", r)
	}
	save(r.Instance, 1, map[string]string{"text": "x"}, "forbidden")
}

func TestProtectedComposerCannotStoreDraft(t *testing.T) {
	app := composerApp(t, "/chat", func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Chat", Text: "Welcome", Protection: &ScreenProtection{LockRoute: "/lock"}, Composer: &Composer{Action: "send", Multiline: true, DraftKey: "room", PersistDraft: true}}, nil
	}, map[string]Handle{"send": func(context.Context, Request) (Result, error) { return Result{}, nil }}, Route{Path: "/lock", Screen: func(context.Context, Request) (Screen, error) { return Screen{Title: "Lock"}, nil }})
	if _, err := app.Render(t.Context(), "/chat", nil); err == nil || !strings.Contains(err.Error(), "unprotected") {
		t.Fatalf("protected draft: %v", err)
	}
}
