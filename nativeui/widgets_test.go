package nativeui

import (
	"context"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/device/widgets"
)

func TestWidgetActionsCapabilityAndValidation(t *testing.T) {
	if !knownCapability(CapabilityWidgetActions) {
		t.Fatal("CapabilityWidgetActions is not registered as a built-in capability")
	}
	plain := ServiceRequest{
		ID:     "widget",
		Commit: true,
		Widget: &widgets.Request{
			Operation: widgets.Publish,
			Snapshot:  &widgets.Snapshot{Title: "Notes", Route: "/notes"},
		},
	}
	if err := plain.Validate(); err != nil || plain.capability() != CapabilityWidgets {
		t.Fatalf("plain widget snapshot failed validation or capability: err=%v cap=%q", err, plain.capability())
	}
	for _, op := range []string{widgets.Clear, widgets.Status} {
		req := ServiceRequest{ID: "widget", Widget: &widgets.Request{Operation: op}}
		if err := req.Validate(); err != nil || req.capability() != CapabilityWidgets {
			t.Fatalf("%s request failed: err=%v cap=%q", op, err, req.capability())
		}
	}
	withActions := ServiceRequest{
		ID: "widget",
		Widget: &widgets.Request{
			Operation: widgets.Publish,
			Snapshot: &widgets.Snapshot{
				Title: "Notes",
				Route: "/notes",
				Actions: []widgets.Action{
					{ID: "new", Label: "New note", Route: "/notes/new"},
				},
			},
		},
	}
	if err := withActions.Validate(); err != nil || withActions.capability() != CapabilityWidgetActions {
		t.Fatalf("widget actions request failed: err=%v cap=%q", err, withActions.capability())
	}
	committing := withActions
	committing.Commit = true
	if committing.Validate() == nil {
		t.Fatal("accepted committing widget actions request")
	}
	competing := withActions
	competing.Clipboard = &sharing.Clipboard{Text: "Copy"}
	if competing.Validate() == nil {
		t.Fatal("accepted competing widget actions and clipboard request")
	}
}

func TestWidgetActionsRequiresWidgetsAndWidgetActionsCapabilities(t *testing.T) {
	ctx := context.Background()
	actions := []widgets.Action{
		{ID: "new", Label: "New note", Route: "/notes/new"},
		{ID: "open", Label: "Recent", Route: "/notes/42?tab=info"},
	}
	for _, tc := range []struct {
		name           string
		renderer       string
		widgetsSupport Support
		actionsSupport Support
		actions        []widgets.Action
		wantAdmitted   bool
	}{
		{
			name:           "plain snapshot without actions on widgets-only host",
			renderer:       "uikit",
			widgetsSupport: SupportAvailable,
			wantAdmitted:   true,
		},
		{
			name:           "interactive actions with both capabilities available",
			renderer:       "android",
			widgetsSupport: SupportAvailable,
			actionsSupport: SupportAvailable,
			actions:        actions,
			wantAdmitted:   true,
		},
		{
			name:           "interactive actions on legacy widgets-only host",
			renderer:       "android",
			widgetsSupport: SupportAvailable,
			actions:        actions,
			wantAdmitted:   false,
		},
		{
			name:           "interactive actions with widget-actions unavailable",
			renderer:       "android",
			widgetsSupport: SupportAvailable,
			actionsSupport: SupportUnavailable,
			actions:        actions,
			wantAdmitted:   false,
		},
		{
			name:           "interactive actions with widget-actions fallback",
			renderer:       "android",
			widgetsSupport: SupportAvailable,
			actionsSupport: SupportFallback,
			actions:        actions,
			wantAdmitted:   false,
		},
		{
			name:           "interactive actions with widgets unavailable",
			renderer:       "android",
			widgetsSupport: SupportUnavailable,
			actionsSupport: SupportAvailable,
			actions:        actions,
			wantAdmitted:   false,
		},
		{
			name:           "interactive actions with widgets fallback",
			renderer:       "android",
			widgetsSupport: SupportFallback,
			actionsSupport: SupportAvailable,
			actions:        actions,
			wantAdmitted:   false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var continuations int
			definition := ServiceRequest{
				ID: "publish-widget",
				Widget: &widgets.Request{
					Operation: widgets.Publish,
					Snapshot: &widgets.Snapshot{
						Title:   "Notes",
						Text:    "Summary",
						Route:   "/notes",
						Actions: tc.actions,
					},
				},
			}
			app, err := New("/notes",
				Route{
					Path: "/notes",
					Screen: func(context.Context, Request) (Screen, error) {
						return Screen{
							Title:   "Notes",
							Actions: []Action{{ID: "publish", Label: "Publish widget"}},
							Form:    &Form{Fields: []Field{{Key: "body", Label: "Body", Kind: "multiline", Value: "saved"}}},
						}, nil
					},
					Actions: map[string]Handle{
						"publish": func(context.Context, Request) (Result, error) {
							return Result{Service: &definition}, nil
						},
					},
					Services: map[string]ServiceRespond{
						"publish-widget": func(_ context.Context, request Request, outcome ServiceResult) (Result, error) {
							continuations++
							if request.Values["body"] != "draft text" || outcome.Status != EffectCompleted || outcome.Widget == nil || !outcome.Widget.Published {
								t.Errorf("unexpected continuation input: values=%v outcome=%+v", request.Values, outcome)
							}
							return Result{Announcement: "Widget updated."}, nil
						},
					},
				},
				Route{Path: "/notes/new", Screen: func(context.Context, Request) (Screen, error) { return Screen{Title: "New"}, nil }},
				Route{Path: "/notes/{id}", Screen: func(context.Context, Request) (Screen, error) { return Screen{Title: "Note"}, nil }},
			)
			if err != nil {
				t.Fatal(err)
			}
			runtime, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			caps := map[Capability]Support{
				CapabilityNavigation: SupportAvailable,
				CapabilityEditor:     SupportAvailable,
			}
			if tc.widgetsSupport != "" {
				caps[CapabilityWidgets] = tc.widgetsSupport
			}
			if tc.actionsSupport != "" {
				caps[CapabilityWidgetActions] = tc.actionsSupport
			}
			connected := serviceCommand(t, ctx, runtime, Command{
				Kind: "hello",
				Hello: &Hello{
					Minimum:      1,
					Maximum:      1,
					Renderer:     tc.renderer,
					Capabilities: caps,
				},
			})
			if connected.Error != nil {
				t.Fatal(connected.Error)
			}
			opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: connected.Connection, Route: "/notes"})
			if opened.Error != nil {
				t.Fatal(opened.Error)
			}
			cmd := Command{
				Kind:       "action",
				Action:     "publish",
				RequestID:  "publish-1",
				Connection: connected.Connection,
				Instance:   opened.Instance,
				Revision:   1,
				Values:     map[string]string{"body": "draft text"},
			}
			acted := serviceCommand(t, ctx, runtime, cmd)
			if acted.Error != nil || acted.ServiceID != "" {
				t.Fatalf("action reply: %+v", acted)
			}
			cmd.Kind = "complete"
			admitted := serviceCommand(t, ctx, runtime, cmd)
			if !tc.wantAdmitted {
				if admitted.Error == nil || admitted.Error.Code != "unsupported" || admitted.ServiceID != "" ||
					(admitted.Response != nil && admitted.Response.Service != nil) || continuations != 0 {
					t.Fatalf("unsupported widget actions admitted: %+v", admitted)
				}
				return
			}
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil || admitted.Response.Service == nil ||
				admitted.Response.Service.Widget == nil || len(admitted.Response.Service.Widget.Snapshot.Actions) != len(tc.actions) {
				t.Fatalf("widget publish refused: %+v", admitted)
			}
			settle := Command{
				Kind:          "service-result",
				RequestID:     "settled-1",
				Connection:    connected.Connection,
				Instance:      opened.Instance,
				Revision:      2,
				Values:        map[string]string{"body": "draft text"},
				ServiceID:     admitted.ServiceID,
				ServiceResult: &ServiceResult{Status: EffectCompleted, Widget: &widgets.State{Published: true}},
			}
			for range 2 {
				if reply := serviceCommand(t, ctx, runtime, settle); reply.Error != nil || reply.Response.Announcement != "Widget updated." {
					t.Fatalf("service result failed: %+v", reply)
				}
			}
			settle.Kind = "complete"
			done := serviceCommand(t, ctx, runtime, settle)
			if done.Error != nil || continuations != 1 || !done.Editor.Dirty || done.Editor.Values["body"] != "draft text" {
				t.Fatalf("settlement lost draft or replayed continuation: %+v calls=%d", done, continuations)
			}
		})
	}
}

func TestWidgetActionsValidatesRegisteredRoutes(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name     string
		snapshot *widgets.Snapshot
		wantOK   bool
	}{
		{
			name: "registered snapshot and parameterized action routes",
			snapshot: &widgets.Snapshot{
				Title: "Notes",
				Route: "/notes",
				Actions: []widgets.Action{
					{ID: "new", Label: "New", Route: "/notes/new"},
					{ID: "item", Label: "Open", Route: "/notes/42?tab=meta"},
				},
			},
			wantOK: true,
		},
		{
			name: "unregistered snapshot route",
			snapshot: &widgets.Snapshot{
				Title: "Notes",
				Route: "/missing",
			},
			wantOK: false,
		},
		{
			name: "unregistered action route",
			snapshot: &widgets.Snapshot{
				Title: "Notes",
				Route: "/notes",
				Actions: []widgets.Action{
					{ID: "new", Label: "New", Route: "/notes/new"},
					{ID: "missing", Label: "Missing", Route: "/secret/admin"},
				},
			},
			wantOK: false,
		},
		{
			name: "external URL action route",
			snapshot: &widgets.Snapshot{
				Title: "Notes",
				Route: "/notes",
				Actions: []widgets.Action{
					{ID: "ext", Label: "External", Route: "https://example.com/notes"},
				},
			},
			wantOK: false,
		},
		{
			name: "traversal action route",
			snapshot: &widgets.Snapshot{
				Title: "Notes",
				Route: "/notes",
				Actions: []widgets.Action{
					{ID: "trav", Label: "Back", Route: "/notes/../secret"},
				},
			},
			wantOK: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, err := New("/notes",
				Route{
					Path: "/notes",
					Screen: func(context.Context, Request) (Screen, error) {
						return Screen{Title: "Notes", Text: "Summary", Actions: []Action{{ID: "publish", Label: "Publish"}}}, nil
					},
					Actions: map[string]Handle{
						"publish": func(context.Context, Request) (Result, error) {
							return Result{Service: &ServiceRequest{
								ID:     "widget",
								Widget: &widgets.Request{Operation: widgets.Publish, Snapshot: tc.snapshot},
							}}, nil
						},
					},
					Services: map[string]ServiceRespond{
						"widget": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil },
					},
				},
				Route{Path: "/notes/new", Screen: func(context.Context, Request) (Screen, error) { return Screen{Title: "New"}, nil }},
				Route{Path: "/notes/{id}", Screen: func(context.Context, Request) (Screen, error) { return Screen{Title: "Note"}, nil }},
			)
			if err != nil {
				t.Fatal(err)
			}
			response, err := app.Dispatch(ctx, "/notes", "publish", nil)
			if tc.wantOK {
				if err != nil || response.Service == nil || response.Service.Widget == nil {
					t.Fatalf("valid routes rejected: resp=%+v err=%v", response, err)
				}
				return
			}
			if err == nil || response.Service != nil {
				t.Fatalf("invalid or unregistered widget route accepted: resp=%+v", response)
			}
		})
	}
}

func TestWidgetActionsRequiresExplicitNonCommittingActionAndRefusesContinuations(t *testing.T) {
	ctx := context.Background()
	actionsRequest := &ServiceRequest{
		ID: "device",
		Widget: &widgets.Request{
			Operation: widgets.Publish,
			Snapshot: &widgets.Snapshot{
				Title:   "Notes",
				Route:   "/device",
				Actions: []widgets.Action{{ID: "open", Label: "Open", Route: "/device"}},
			},
		},
	}
	for _, tc := range []struct {
		name          string
		commit, clear bool
		wantErr       string
	}{
		{name: "non-committing action"},
		{name: "committing action", commit: true, wantErr: "nativeui: widget actions require a non-committing action"},
		{name: "clear draft", clear: true, wantErr: "nativeui: widget actions require an action that preserves the editor"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, err := New("/device", Route{
				Path: "/device",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{
						Title:   "Device",
						Text:    "Widgets",
						Actions: []Action{{ID: "publish", Label: "Publish", Commit: tc.commit}},
					}, nil
				},
				Actions: map[string]Handle{
					"publish": func(context.Context, Request) (Result, error) {
						return Result{Service: actionsRequest, ClearDraft: tc.clear}, nil
					},
				},
				Services: map[string]ServiceRespond{
					"device": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil },
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			response, err := app.Dispatch(ctx, "/device", "publish", nil)
			if tc.wantErr == "" {
				if err != nil || response.Service == nil || response.Service.Widget == nil {
					t.Fatalf("refused non-committing widget actions: resp=%+v err=%v", response, err)
				}
				return
			}
			if err == nil || err.Error() != tc.wantErr {
				t.Fatalf("Dispatch error = %v, want %q", err, tc.wantErr)
			}
		})
	}

	t.Run("service continuation refused with invalid_request", func(t *testing.T) {
		hello := serviceHello("android")
		hello.Capabilities[CapabilityWidgets] = SupportAvailable
		hello.Capabilities[CapabilityWidgetActions] = SupportAvailable
		first := &ServiceRequest{ID: "device", OpenURL: &links.Open{URL: "https://example.org/"}}
		runtime, command := serviceFixtureWithHello(t, first, func(context.Context, Request, ServiceResult) (Result, error) {
			return Result{Service: actionsRequest}, nil
		}, nil, hello)
		command.Kind, command.RequestID, command.Action = "action", "start", "start"
		if reply := serviceCommand(t, ctx, runtime, command); reply.Error != nil {
			t.Fatal(reply.Error)
		}
		command.Kind = "complete"
		openReply := serviceCommand(t, ctx, runtime, command)
		if openReply.Error != nil || openReply.ServiceID == "" {
			t.Fatalf("openURL action failed: %+v", openReply)
		}
		settle := command
		settle.Kind, settle.RequestID, settle.Action = "service-result", "settle-open", ""
		settle.ServiceID, settle.ServiceResult = openReply.ServiceID, &ServiceResult{Status: EffectCompleted}
		if reply := serviceCommand(t, ctx, runtime, settle); reply.Error != nil {
			t.Fatal(reply.Error)
		}
		settle.Kind = "complete"
		reply := serviceCommand(t, ctx, runtime, settle)
		if reply.Error == nil || reply.Error.Code != "invalid_request" || reply.ServiceID != "" || (reply.Response != nil && reply.Response.Service != nil) {
			t.Fatalf("service continuation was allowed to publish widget actions: %+v", reply)
		}
	})
}
