package nativeui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestTypedAPIsPreserveWireAndServiceErrors(t *testing.T) {
	cause := errors.New("application validation")
	app, err := New("/items", Route{Path: "/items", Screen: func(_ context.Context, request Request) (Screen, error) {
		return Screen{Title: "Items", Text: "Content", Actions: []Action{{ID: "save", Label: "Save"}}}, nil
	}, Actions: map[string]Handle{"save": func(_ context.Context, request Request) (Result, error) {
		if request.Values["title"] == "invalid" {
			return Result{}, fmt.Errorf("save: %w", &ActionError{Code: "validation", Message: "A title is required", Fields: map[string]string{"title": "Required"}, Err: cause})
		}
		return Result{ClearDraft: true, Announcement: request.Values["title"]}, nil
	}}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	values := map[string]string{"title": "Typed value"}
	screen, err := app.Render(ctx, "/items?search=query", values)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := app.RenderJSON(ctx, "/items?search=query", `{"title":"Typed value"}`)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Response
	if err := json.Unmarshal([]byte(encoded), &decoded); err != nil || !reflect.DeepEqual(decoded, Response{Version: 1, Screen: &screen}) {
		t.Fatalf("typed render changed wire v1: %s %v", encoded, err)
	}
	response, err := app.Dispatch(ctx, "/items", "save", values)
	if err != nil || !response.ClearDraft || response.Announcement != values["title"] {
		t.Fatalf("typed dispatch: %+v %v", response, err)
	}
	_, err = app.Dispatch(ctx, "/items", "save", map[string]string{"title": "invalid"})
	var failure *ActionError
	if !errors.As(err, &failure) || !errors.Is(err, cause) || failure.Fields["title"] != "Required" {
		t.Fatalf("service error chain lost: %v", err)
	}
	metadata := app.Routes()
	metadata[0].Path, metadata[0].Actions[0] = "/external", "privileged"
	resolved, err := app.Resolve("/items?search=test")
	if err != nil || resolved.Path != "/items" || !reflect.DeepEqual(resolved.Actions, []string{"save"}) {
		t.Fatalf("metadata changed registry: %+v %v", resolved, err)
	}
}

func TestTypedDestinationValidation(t *testing.T) {
	app, err := New("/items", Route{Path: "/items", Screen: func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Items", List: &List{Rows: []Row{{Title: "Unsafe", Destination: "https://external.example/"}}}}, nil
	}}, Route{Path: "/items/{id}", Screen: func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Item", Text: "Safe"}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, destination := range []string{"/items/.", "/items/..", "/items/%2e%2e", "/items/%00", "/items/%5cpath", "/items?bad=%zz", "https://external.example/items", "//external.example/items"} {
		if _, err := app.Resolve(destination); err == nil {
			t.Errorf("accepted unsafe destination %q", destination)
		}
	}
	if _, err := app.Render(context.Background(), "/items", nil); !errors.Is(err, ErrInvalidRoute) {
		t.Fatalf("unsafe row escaped validation: %v", err)
	}
	values := make(map[string]string)
	for index := 0; index < 129; index++ {
		values[fmt.Sprint(index)] = "value"
	}
	if _, err := app.Render(context.Background(), "/items/42", values); err == nil {
		t.Fatal("typed inputs bypassed field limits")
	}
}

func TestComboboxFieldValidationAndSubmission(t *testing.T) {
	ctx := context.Background()
	makeApp := func(field Field) *App {
		t.Helper()
		app, err := New("/form", Route{
			Path: "/form",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{
					Title:   "Edit Issue",
					Actions: []Action{{ID: "save", Label: "Save", Primary: true, Commit: true}},
					Form:    &Form{Fields: []Field{field}},
				}, nil
			},
			Actions: map[string]Handle{
				"save": func(_ context.Context, req Request) (Result, error) {
					return Result{Announcement: req.Values[field.Key]}, nil
				},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return app
	}

	options := []Option{
		{Value: "proj-alpha", Label: "Project Alpha"},
		{Value: "proj-beta", Label: "Project Beta"},
		{Value: "proj-archived", Label: "Archived Project", Disabled: true},
	}

	t.Run("valid optional combobox", func(t *testing.T) {
		app := makeApp(Field{
			Key:         "project",
			Label:       "Project",
			Placeholder: "Search projects…",
			Kind:        FieldCombobox,
			Value:       "proj-alpha",
			Options:     options,
		})
		screen, err := app.Render(ctx, "/form", nil)
		if err != nil {
			t.Fatalf("render failed: %v", err)
		}
		outline := Outline(app, screen)
		if len(outline.Fields) != 1 || outline.Fields[0].Kind != FieldCombobox || outline.Fields[0].Options != 3 {
			t.Fatalf("unexpected combobox outline: %+v", outline.Fields)
		}
		if res, err := app.Dispatch(ctx, "/form", "save", map[string]string{"project": "proj-beta"}); err != nil || res.Announcement != "proj-beta" {
			t.Fatalf("valid submission failed: %+v %v", res, err)
		}
		if res, err := app.Dispatch(ctx, "/form", "save", map[string]string{"project": ""}); err != nil || res.Announcement != "" {
			t.Fatalf("empty optional submission failed: %+v %v", res, err)
		}
		if _, err := app.Dispatch(ctx, "/form", "save", map[string]string{"project": "unknown"}); err == nil {
			t.Fatal("accepted unknown combobox value")
		}
		if _, err := app.Dispatch(ctx, "/form", "save", map[string]string{"project": "proj-archived"}); err == nil {
			t.Fatal("accepted disabled combobox option")
		}
	})

	t.Run("required combobox rejects empty unless empty option exists", func(t *testing.T) {
		reqApp := makeApp(Field{
			Key:      "project",
			Label:    "Project",
			Kind:     FieldCombobox,
			Required: true,
			Options:  options,
		})
		if _, err := reqApp.Render(ctx, "/form", nil); err != nil {
			t.Fatalf("empty initial required combobox must render: %v", err)
		}
		var actionErr *ActionError
		if _, err := reqApp.Dispatch(ctx, "/form", "save", map[string]string{"project": ""}); !errors.As(err, &actionErr) || actionErr.Fields["project"] != "Required." {
			t.Fatalf("expected required validation error, got %v", err)
		}
		if res, err := reqApp.Dispatch(ctx, "/form", "save", map[string]string{"project": "proj-alpha"}); err != nil || res.Announcement != "proj-alpha" {
			t.Fatalf("valid required submission failed: %+v %v", res, err)
		}

		withEmpty := makeApp(Field{
			Key:      "project",
			Label:    "Project",
			Kind:     FieldCombobox,
			Required: true,
			Options: []Option{
				{Value: "", Label: "Unassigned"},
				{Value: "proj-alpha", Label: "Project Alpha"},
			},
		})
		if res, err := withEmpty.Dispatch(ctx, "/form", "save", map[string]string{"project": ""}); err != nil || res.Announcement != "" {
			t.Fatalf("required combobox with explicit empty option rejected empty: %+v %v", res, err)
		}

		withDisabledEmpty := makeApp(Field{
			Key:      "project",
			Label:    "Project",
			Kind:     FieldCombobox,
			Required: true,
			Options: []Option{
				{Value: "", Label: "Retired Empty", Disabled: true},
				{Value: "proj-alpha", Label: "Project Alpha"},
			},
		})
		var disabledEmptyErr *ActionError
		if _, err := withDisabledEmpty.Dispatch(ctx, "/form", "save", map[string]string{"project": ""}); !errors.As(err, &disabledEmptyErr) || disabledEmptyErr.Fields["project"] != "Required." {
			t.Fatalf("required combobox with disabled empty option must reject empty, got %v", err)
		}

		requiredSelectWithEmpty := makeApp(Field{
			Key:      "team",
			Label:    "Team",
			Kind:     "select",
			Required: true,
			Options: []Option{
				{Value: "", Label: "Unassigned"},
				{Value: "eng", Label: "Engineering"},
			},
		})
		var selectEmptyErr *ActionError
		if _, err := requiredSelectWithEmpty.Dispatch(ctx, "/form", "save", map[string]string{"team": ""}); !errors.As(err, &selectEmptyErr) || selectEmptyErr.Fields["team"] != "Required." {
			t.Fatalf("required select with enabled empty option must still reject empty, got %v", err)
		}
	})

	t.Run("runtime submission checks", func(t *testing.T) {
		app := makeApp(Field{
			Key:      "project",
			Label:    "Project",
			Kind:     FieldCombobox,
			Required: true,
			Value:    "proj-alpha",
			Options:  options,
		})
		rt, err := NewRuntime(app, RuntimeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		hello := rt.Handle(ctx, Command{
			Version: ProtocolVersion,
			Kind:    "hello",
			Hello: &Hello{
				Minimum: 1, Maximum: 1, Renderer: "uikit",
				Capabilities: map[Capability]Support{
					CapabilityNavigation: SupportAvailable,
					CapabilityEditor:     SupportAvailable,
				},
			},
		})
		if hello.Error != nil {
			t.Fatalf("hello failed: %+v", hello)
		}
		opened := rt.Handle(ctx, Command{Version: ProtocolVersion, Kind: "open", Connection: hello.Connection, Route: "/form"})
		if opened.Error != nil {
			t.Fatalf("open failed: %+v", opened)
		}
		bad := rt.Handle(ctx, Command{
			Version: ProtocolVersion, Kind: "action", Connection: hello.Connection,
			Instance: opened.Instance, Revision: opened.Revision, RequestID: "req-bad",
			Action: "save", Values: map[string]string{"project": "bogus"},
		})
		if bad.Error == nil || bad.Error.Code != "validation" || bad.Error.Fields["project"] == "" {
			t.Fatalf("runtime accepted invalid combobox value: %+v", bad)
		}
		good := rt.Handle(ctx, Command{
			Version: ProtocolVersion, Kind: "action", Connection: hello.Connection,
			Instance: opened.Instance, Revision: opened.Revision, RequestID: "req-good",
			Action: "save", Values: map[string]string{"project": "proj-beta"},
		})
		if good.Error != nil || good.Response == nil || good.Response.Announcement != "proj-beta" {
			t.Fatalf("runtime rejected valid combobox submission: %+v", good)
		}
	})

	t.Run("max options bounds", func(t *testing.T) {
		makeOptions := func(n int) []Option {
			out := make([]Option, n)
			for i := range n {
				out[i] = Option{Value: fmt.Sprintf("opt-%d", i), Label: fmt.Sprintf("Option %d", i)}
			}
			return out
		}
		if _, err := makeApp(Field{Key: "project", Label: "Project", Kind: FieldCombobox, Options: makeOptions(MaxComboboxOptions)}).Render(ctx, "/form", nil); err != nil {
			t.Fatalf("combobox with %d options failed: %v", MaxComboboxOptions, err)
		}
		if _, err := makeApp(Field{Key: "project", Label: "Project", Kind: FieldCombobox, Options: makeOptions(MaxComboboxOptions + 1)}).Render(ctx, "/form", nil); err == nil {
			t.Fatalf("combobox with %d options should fail", MaxComboboxOptions+1)
		}
		if _, err := makeApp(Field{Key: "tag", Label: "Tag", Kind: "select", Options: makeOptions(256)}).Render(ctx, "/form", nil); err != nil {
			t.Fatalf("select with 256 options failed: %v", err)
		}
		if _, err := makeApp(Field{Key: "tag", Label: "Tag", Kind: "select", Options: makeOptions(257)}).Render(ctx, "/form", nil); err == nil {
			t.Fatal("select with 257 options should fail")
		}
	})

	t.Run("invalid definitions rejected", func(t *testing.T) {
		longText := strings.Repeat("a", 257)
		cases := []struct {
			name  string
			field Field
		}{
			{"no options", Field{Key: "p", Label: "Project", Kind: FieldCombobox}},
			{"duplicate option value", Field{Key: "p", Label: "Project", Kind: FieldCombobox, Options: []Option{{Value: "a", Label: "A"}, {Value: "a", Label: "B"}}}},
			{"unsafe option value", Field{Key: "p", Label: "Project", Kind: FieldCombobox, Options: []Option{{Value: "bad value", Label: "A"}}}},
			{"blank option label", Field{Key: "p", Label: "Project", Kind: FieldCombobox, Options: []Option{{Value: "a", Label: "   "}}}},
			{"control char in option label", Field{Key: "p", Label: "Project", Kind: FieldCombobox, Options: []Option{{Value: "a", Label: "Line1\nLine2"}}}},
			{"overlong option label", Field{Key: "p", Label: "Project", Kind: FieldCombobox, Options: []Option{{Value: "a", Label: longText}}}},
			{"control char in field label", Field{Key: "p", Label: "Project\nName", Kind: FieldCombobox, Options: []Option{{Value: "a", Label: "A"}}}},
			{"overlong field label", Field{Key: "p", Label: longText, Kind: FieldCombobox, Options: []Option{{Value: "a", Label: "A"}}}},
			{"control char in placeholder", Field{Key: "p", Label: "Project", Placeholder: "Search\there", Kind: FieldCombobox, Options: []Option{{Value: "a", Label: "A"}}}},
			{"overlong placeholder", Field{Key: "p", Label: "Project", Placeholder: longText, Kind: FieldCombobox, Options: []Option{{Value: "a", Label: "A"}}}},
			{"initial value not in options", Field{Key: "p", Label: "Project", Kind: FieldCombobox, Value: "missing", Options: []Option{{Value: "a", Label: "A"}}}},
			{"initial value on disabled option", Field{Key: "p", Label: "Project", Kind: FieldCombobox, Value: "a", Options: []Option{{Value: "a", Label: "A", Disabled: true}}}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := makeApp(tc.field).Render(ctx, "/form", nil); err == nil {
					t.Errorf("accepted invalid combobox field: %+v", tc.field)
				}
			})
		}
	})
}
