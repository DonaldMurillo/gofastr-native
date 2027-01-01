package nativeui

import (
	"context"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/quickactions"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/device/spotlight"
	"github.com/DonaldMurillo/gofastr-native/device/widgets"
)

func TestWidgetActionsCapabilityAndValidation(t *testing.T) {
	if !knownCapability(CapabilityWidgetActions) {
		t.Fatal("CapabilityWidgetActions is not registered as a built-in capability")
	}
	plain := ServiceRequest{ID: "widget", Commit: true, Widget: &widgets.Request{Operation: widgets.Publish, Snapshot: &widgets.Snapshot{Title: "Notes", Route: "/notes"}}}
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
		ID:     "widget",
		Widget: &widgets.Request{Operation: widgets.Publish, Snapshot: &widgets.Snapshot{Title: "Notes", Route: "/notes", Actions: []widgets.Action{{ID: "new", Label: "New note", Route: "/notes/new"}}}},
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
	actions := []widgets.Action{{ID: "new", Label: "New note", Route: "/notes/new"}, {ID: "open", Label: "Recent", Route: "/notes/42?tab=info"}}
	for _, tc := range []struct {
		name, renderer                 string
		widgetsSupport, actionsSupport Support
		actions                        []widgets.Action
		wantAdmitted                   bool
	}{
		{"plain snapshot without actions on widgets-only host", "uikit", SupportAvailable, "", nil, true},
		{"interactive actions with both capabilities available", "android", SupportAvailable, SupportAvailable, actions, true},
		{"interactive actions on legacy widgets-only host", "android", SupportAvailable, "", actions, false},
		{"interactive actions with widget-actions unavailable", "android", SupportAvailable, SupportUnavailable, actions, false},
		{"interactive actions with widget-actions fallback", "android", SupportAvailable, SupportFallback, actions, false},
		{"interactive actions with widgets unavailable", "android", SupportUnavailable, SupportAvailable, actions, false},
		{"interactive actions with widgets fallback", "android", SupportFallback, SupportAvailable, actions, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var continuations int
			definition := ServiceRequest{ID: "publish-widget", Widget: &widgets.Request{Operation: widgets.Publish, Snapshot: &widgets.Snapshot{Title: "Notes", Text: "Summary", Route: "/notes", Actions: tc.actions}}}
			app, err := New("/notes",
				Route{
					Path: "/notes",
					Screen: func(context.Context, Request) (Screen, error) {
						return Screen{Title: "Notes", Actions: []Action{{ID: "publish", Label: "Publish widget"}}, Form: &Form{Fields: []Field{{Key: "body", Label: "Body", Kind: "multiline", Value: "saved"}}}}, nil
					},
					Actions: map[string]Handle{"publish": func(context.Context, Request) (Result, error) { return Result{Service: &definition}, nil }},
					Services: map[string]ServiceRespond{"publish-widget": func(_ context.Context, request Request, outcome ServiceResult) (Result, error) {
						continuations++
						if request.Values["body"] != "draft text" || outcome.Status != EffectCompleted || outcome.Widget == nil || !outcome.Widget.Published {
							t.Errorf("unexpected continuation input: values=%v outcome=%+v", request.Values, outcome)
						}
						return Result{Announcement: "Widget updated."}, nil
					}},
				},
				Route{Path: "/notes/new", Screen: func(context.Context, Request) (Screen, error) { return Screen{Title: "New"}, nil }},
				Route{Path: "/notes/{id}", Screen: func(context.Context, Request) (Screen, error) { return Screen{Title: "Note"}, nil }},
			)
			if err != nil {
				t.Fatal(err)
			}
			rt, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			caps := map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable}
			if tc.widgetsSupport != "" {
				caps[CapabilityWidgets] = tc.widgetsSupport
			}
			if tc.actionsSupport != "" {
				caps[CapabilityWidgetActions] = tc.actionsSupport
			}
			connected := serviceCommand(t, ctx, rt, Command{Kind: "hello", Hello: &Hello{Minimum: 1, Maximum: 1, Renderer: tc.renderer, Capabilities: caps}})
			if connected.Error != nil {
				t.Fatal(connected.Error)
			}
			opened := serviceCommand(t, ctx, rt, Command{Kind: "open", Connection: connected.Connection, Route: "/notes"})
			if opened.Error != nil {
				t.Fatal(opened.Error)
			}
			cmd := Command{Kind: "action", Action: "publish", RequestID: "publish-1", Connection: connected.Connection, Instance: opened.Instance, Revision: 1, Values: map[string]string{"body": "draft text"}}
			if acted := serviceCommand(t, ctx, rt, cmd); acted.Error != nil || acted.ServiceID != "" {
				t.Fatalf("action reply: %+v", acted)
			}
			cmd.Kind = "complete"
			admitted := serviceCommand(t, ctx, rt, cmd)
			if !tc.wantAdmitted {
				assertRefusedCode(t, admitted, "unsupported", "widget actions")
				if continuations != 0 {
					t.Fatalf("continuations = %d, want 0", continuations)
				}
				return
			}
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil || admitted.Response.Service == nil ||
				admitted.Response.Service.Widget == nil || len(admitted.Response.Service.Widget.Snapshot.Actions) != len(tc.actions) {
				t.Fatalf("widget publish refused: %+v", admitted)
			}
			settle := Command{
				Kind: "service-result", RequestID: "settled-1", Connection: connected.Connection, Instance: opened.Instance,
				Revision: 2, Values: map[string]string{"body": "draft text"}, ServiceID: admitted.ServiceID,
				ServiceResult: &ServiceResult{Status: EffectCompleted, Widget: &widgets.State{Published: true}},
			}
			for range 2 {
				if reply := serviceCommand(t, ctx, rt, settle); reply.Error != nil || reply.Response.Announcement != "Widget updated." {
					t.Fatalf("service result failed: %+v", reply)
				}
			}
			settle.Kind = "complete"
			if done := serviceCommand(t, ctx, rt, settle); done.Error != nil || continuations != 1 || !done.Editor.Dirty || done.Editor.Values["body"] != "draft text" {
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
		{"registered snapshot and parameterized action routes", &widgets.Snapshot{Title: "Notes", Route: "/notes", Actions: []widgets.Action{{ID: "new", Label: "New", Route: "/notes/new"}, {ID: "item", Label: "Open", Route: "/notes/42?tab=meta"}}}, true},
		{"unregistered snapshot route", &widgets.Snapshot{Title: "Notes", Route: "/missing"}, false},
		{"unregistered action route", &widgets.Snapshot{Title: "Notes", Route: "/notes", Actions: []widgets.Action{{ID: "new", Label: "New", Route: "/notes/new"}, {ID: "missing", Label: "Missing", Route: "/secret/admin"}}}, false},
		{"external URL action route", &widgets.Snapshot{Title: "Notes", Route: "/notes", Actions: []widgets.Action{{ID: "ext", Label: "External", Route: "https://example.com/notes"}}}, false},
		{"traversal action route", &widgets.Snapshot{Title: "Notes", Route: "/notes", Actions: []widgets.Action{{ID: "trav", Label: "Back", Route: "/notes/../secret"}}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, err := New("/notes",
				Route{
					Path: "/notes",
					Screen: func(context.Context, Request) (Screen, error) {
						return Screen{Title: "Notes", Text: "Summary", Actions: []Action{{ID: "publish", Label: "Publish"}}}, nil
					},
					Actions: map[string]Handle{"publish": func(context.Context, Request) (Result, error) {
						return Result{Service: &ServiceRequest{ID: "widget", Widget: &widgets.Request{Operation: widgets.Publish, Snapshot: tc.snapshot}}}, nil
					}},
					Services: map[string]ServiceRespond{"widget": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil }},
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
			} else if err == nil || response.Service != nil {
				t.Fatalf("invalid or unregistered widget route accepted: resp=%+v", response)
			}
		})
	}
}

func TestWidgetActionsRequiresExplicitNonCommittingActionAndRefusesContinuations(t *testing.T) {
	ctx := context.Background()
	actionsRequest := &ServiceRequest{ID: "device", Widget: &widgets.Request{Operation: widgets.Publish, Snapshot: &widgets.Snapshot{Title: "Notes", Route: "/device", Actions: []widgets.Action{{ID: "open", Label: "Open", Route: "/device"}}}}}
	for _, tc := range []struct {
		name          string
		commit, clear bool
		wantErr       string
	}{
		{"non-committing action", false, false, ""},
		{"committing action", true, false, "nativeui: widget actions require a non-committing action"},
		{"clear draft", false, true, "nativeui: widget actions require an action that preserves the editor"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, err := New("/device", Route{
				Path: "/device",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Device", Text: "Widgets", Actions: []Action{{ID: "publish", Label: "Publish", Commit: tc.commit}}}, nil
				},
				Actions: map[string]Handle{"publish": func(context.Context, Request) (Result, error) {
					return Result{Service: actionsRequest, ClearDraft: tc.clear}, nil
				}},
				Services: map[string]ServiceRespond{"device": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil }},
			})
			if err != nil {
				t.Fatal(err)
			}
			response, err := app.Dispatch(ctx, "/device", "publish", nil)
			if tc.wantErr == "" {
				if err != nil || response.Service == nil || response.Service.Widget == nil {
					t.Fatalf("refused non-committing widget actions: resp=%+v err=%v", response, err)
				}
			} else if err == nil || err.Error() != tc.wantErr {
				t.Fatalf("Dispatch error = %v, want %q", err, tc.wantErr)
			}
		})
	}

	t.Run("service continuation refused with invalid_request", func(t *testing.T) {
		hello := serviceHello("android")
		hello.Capabilities[CapabilityWidgets] = SupportAvailable
		hello.Capabilities[CapabilityWidgetActions] = SupportAvailable
		rt, cmd := serviceFixtureWithHello(t, &ServiceRequest{ID: "device", OpenURL: &links.Open{URL: "https://example.org/"}}, func(context.Context, Request, ServiceResult) (Result, error) {
			return Result{Service: actionsRequest}, nil
		}, nil, hello)
		openReply := runStartService(t, rt, cmd)
		if openReply.Error != nil || openReply.ServiceID == "" {
			t.Fatalf("openURL action failed: %+v", openReply)
		}
		assertRefusedCode(t, settleServiceCmd(t, rt, cmd, "settle-open", openReply.ServiceID, &ServiceResult{Status: EffectCompleted}), "invalid_request", "widget continuation")
	})
}

func TestQuickActionsAndSpotlightServices(t *testing.T) {
	ctx := context.Background()
	for _, capName := range []Capability{CapabilityQuickActions, CapabilitySpotlight} {
		if !knownCapability(capName) {
			t.Fatalf("%s is not registered", capName)
		}
	}
	qaReq := &ServiceRequest{ID: "qa", QuickActions: &quickactions.Request{Operation: quickactions.Publish, Items: []quickactions.Item{{ID: "new", Title: "New", Icon: "add", Route: "/notes/new"}}}}
	spReq := &ServiceRequest{ID: "sp", Spotlight: &spotlight.Request{Operation: spotlight.Publish, Domain: "notes", Items: []spotlight.Item{{ID: "n1", Title: "Shopping", Route: "/notes/1"}}}}
	if err := qaReq.Validate(); err != nil || qaReq.capability() != CapabilityQuickActions {
		t.Fatalf("qa validate/cap: %v %s", err, qaReq.capability())
	}
	if err := spReq.Validate(); err != nil || spReq.capability() != CapabilitySpotlight {
		t.Fatalf("sp validate/cap: %v %s", err, spReq.capability())
	}
	app, err := New("/notes",
		Route{
			Path: "/notes",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Notes", Text: "Summary", Actions: []Action{{ID: "qa", Label: "QA"}, {ID: "sp", Label: "SP"}, {ID: "bad", Label: "Bad"}}}, nil
			},
			Actions: map[string]Handle{
				"qa": func(context.Context, Request) (Result, error) { return Result{Service: qaReq}, nil },
				"sp": func(context.Context, Request) (Result, error) { return Result{Service: spReq}, nil },
				"bad": func(context.Context, Request) (Result, error) {
					return Result{Service: &ServiceRequest{ID: "qa", QuickActions: &quickactions.Request{Operation: quickactions.Publish, Items: []quickactions.Item{{ID: "x", Title: "X", Route: "/missing"}}}}}, nil
				},
			},
			Services: map[string]ServiceRespond{
				"qa": func(context.Context, Request, ServiceResult) (Result, error) {
					return Result{Announcement: "QA done"}, nil
				},
				"sp": func(context.Context, Request, ServiceResult) (Result, error) {
					return Result{Announcement: "SP done"}, nil
				},
			},
		},
		Route{Path: "/notes/new", Screen: func(context.Context, Request) (Screen, error) { return Screen{Title: "New", Text: "New"}, nil }},
		Route{Path: "/notes/{id}", Screen: func(context.Context, Request) (Screen, error) { return Screen{Title: "Note", Text: "Note"}, nil }},
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.Dispatch(ctx, "/notes", "bad", nil); err == nil {
		t.Fatal("accepted unregistered quick-action route")
	}
	rt, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hello := serviceHello("uikit")
	hello.Capabilities[CapabilityQuickActions] = SupportAvailable
	hello.Capabilities[CapabilitySpotlight] = SupportAvailable
	conn := serviceCommand(t, ctx, rt, Command{Kind: "hello", Hello: hello})
	if conn.Error != nil {
		t.Fatal(conn.Error)
	}
	opened := serviceCommand(t, ctx, rt, Command{Kind: "open", Connection: conn.Connection, Route: "/notes"})
	if opened.Error != nil || opened.Instance == "" {
		t.Fatalf("open failed: %+v", opened)
	}
	rev := uint64(1)
	for _, tc := range []struct {
		action string
		res    ServiceResult
		want   string
	}{
		{"qa", ServiceResult{Status: EffectCompleted, QuickActions: &quickactions.State{Published: true, Count: 1}}, "QA done"},
		{"sp", ServiceResult{Status: EffectCompleted, Spotlight: &spotlight.State{Published: true, Domain: "notes", Count: 1}}, "SP done"},
	} {
		cmd := Command{Kind: "action", Action: tc.action, RequestID: "req-" + tc.action, Connection: conn.Connection, Instance: opened.Instance, Revision: rev}
		if r := serviceCommand(t, ctx, rt, cmd); r.Error != nil {
			t.Fatalf("%s action: %+v", tc.action, r)
		}
		cmd.Kind = "complete"
		admitted := serviceCommand(t, ctx, rt, cmd)
		if admitted.Error != nil || admitted.ServiceID == "" {
			t.Fatalf("%s complete: %+v", tc.action, admitted)
		}
		rev++
		settle := Command{Kind: "service-result", RequestID: "settle-" + tc.action, Connection: conn.Connection, Instance: opened.Instance, Revision: rev, ServiceID: admitted.ServiceID, ServiceResult: &tc.res}
		settled := serviceCommand(t, ctx, rt, settle)
		if settled.Error != nil || settled.Response == nil || settled.Response.Announcement != tc.want {
			t.Fatalf("%s settle: %+v", tc.action, settled)
		}
		settle.Kind = "complete"
		if done := serviceCommand(t, ctx, rt, settle); done.Error != nil {
			t.Fatalf("%s settle complete: %+v", tc.action, done)
		}
		rev++
	}
}
