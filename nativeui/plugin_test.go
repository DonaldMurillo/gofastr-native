package nativeui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
)

// testPlugin is a Plugin built from a function.
type testPlugin struct {
	name     string
	requires []string
	init     func(*Builder) error
}

func (plugin testPlugin) Name() string              { return plugin.name }
func (plugin testPlugin) Init(b *Builder) error     { return plugin.init(b) }
func (plugin testPlugin) Requires() []string        { return plugin.requires }
func noop(context.Context, Request) (Result, error) { return Result{}, nil }

func homeRoute() Route {
	return Route{Path: "/home", Screen: func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Home", Text: "Welcome", Actions: []Action{{ID: "open", Label: "Open"}}}, nil
	}, Actions: map[string]Handle{"open": noop}}
}

func TestPluginsAddScreensAndHookIntoOtherRoutes(t *testing.T) {
	var log []string
	audit := testPlugin{name: "audit", init: func(b *Builder) error {
		b.UseAction(func(info ActionInfo, next Handle) Handle {
			return func(ctx context.Context, request Request) (Result, error) {
				log = append(log, info.Owner+":"+info.Route+":"+info.Action)
				return next(ctx, request)
			}
		})
		return nil
	}}
	share := testPlugin{name: "share", init: func(b *Builder) error {
		b.Routes(Route{Path: "/share", Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Share", Text: "Shared"}, nil
		}})
		b.Extend("/home", RouteExtension{
			Actions: map[string]Handle{"share": func(context.Context, Request) (Result, error) {
				return Result{Navigation: &Navigation{Kind: "push", Route: "/share"}}, nil
			}},
			Decorate: func(_ context.Context, _ Request, screen Screen) (Screen, error) {
				screen.Actions = append(screen.Actions, Action{ID: "share", Label: "Share"})
				return screen, nil
			},
		})
		b.Extend(AllRoutes, RouteExtension{Decorate: func(_ context.Context, _ Request, screen Screen) (Screen, error) {
			screen.Title += " ·"
			return screen, nil
		}})
		return nil
	}}
	app, err := Build(Config{Root: "/home", Routes: []Route{homeRoute()}, Plugins: []Plugin{audit, share}})
	if err != nil {
		t.Fatal(err)
	}
	if got := app.Plugins(); !slices.Equal(got, []string{"audit", "share"}) {
		t.Fatalf("plugins %v", got)
	}
	screen, err := app.Render(context.Background(), "/home", nil)
	if err != nil {
		t.Fatal(err)
	}
	if screen.Title != "Home ·" || len(screen.Actions) != 2 || screen.Actions[1].ID != "share" {
		t.Fatalf("decorated screen %+v", screen)
	}
	if share, err := app.Render(context.Background(), "/share", nil); err != nil || share.Title != "Share ·" {
		t.Fatalf("plugin screen %+v %v", share, err)
	}
	result, err := app.Dispatch(context.Background(), "/home", "share", nil)
	if err != nil || result.Navigation == nil || result.Navigation.Route != "/share" {
		t.Fatalf("plugin action %+v %v", result, err)
	}
	if _, err := app.Dispatch(context.Background(), "/home", "open", nil); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(log, []string{"share:/home:share", ":/home:open"}) {
		t.Fatalf("middleware saw %v", log)
	}
}

func TestPluginConflictsNameTheirOwners(t *testing.T) {
	plugin := func(name string, init func(*Builder) error) Plugin { return testPlugin{name: name, init: init} }
	cases := []struct {
		name    string
		plugins []Plugin
		want    string
	}{
		{"route taken by the app", []Plugin{plugin("a", func(b *Builder) error { b.Routes(homeRoute()); return nil })}, "plugin a registers route \"/home\", which the app already registered"},
		{"several conflicts", []Plugin{plugin("a", func(b *Builder) error {
			b.Extend("/home", RouteExtension{Actions: map[string]Handle{"z": noop, "a": noop}})
			b.Extend("/home", RouteExtension{Actions: map[string]Handle{"z": noop, "a": noop}})
			return nil
		})}, "adds action \"a\""},
		{"action taken by the app", []Plugin{plugin("a", func(b *Builder) error {
			b.Extend("/home", RouteExtension{Actions: map[string]Handle{"open": noop}})
			return nil
		})}, "plugin a adds action \"open\" to /home, which the app already defines"},
		{"action taken by a plugin", []Plugin{
			plugin("a", func(b *Builder) error {
				b.Extend("/home", RouteExtension{Actions: map[string]Handle{"x": noop}})
				return nil
			}),
			plugin("b", func(b *Builder) error {
				b.Extend("/home", RouteExtension{Actions: map[string]Handle{"x": noop}})
				return nil
			}),
		}, "which plugin a already defines"},
		{"unknown route", []Plugin{plugin("a", func(b *Builder) error { b.Extend("/missing", RouteExtension{}); return nil })}, "no app route or plugin registers"},
		{"handlers on every route", []Plugin{plugin("a", func(b *Builder) error {
			b.Extend(AllRoutes, RouteExtension{Actions: map[string]Handle{"x": noop}})
			return nil
		})}, "can only decorate"},
		{"duplicate plugin", []Plugin{plugin("a", func(*Builder) error { return nil }), plugin("a", func(*Builder) error { return nil })}, "registered twice"},
		{"missing dependency", []Plugin{testPlugin{name: "a", requires: []string{"b"}, init: func(*Builder) error { return nil }}}, "requires plugin b"},
		{"cycle", []Plugin{
			testPlugin{name: "a", requires: []string{"b"}, init: func(*Builder) error { return nil }},
			testPlugin{name: "b", requires: []string{"a"}, init: func(*Builder) error { return nil }},
		}, "cycle"},
		{"init error", []Plugin{plugin("a", func(*Builder) error { return errors.New("no store") })}, "plugin a: no store"},
	}
	for _, c := range cases {
		_, err := Build(Config{Root: "/home", Routes: []Route{homeRoute()}, Plugins: c.plugins})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
	// A plugin's attachment must not change the caller's route maps.
	route := homeRoute()
	if _, err := Build(Config{Root: "/home", Routes: []Route{route}, Plugins: []Plugin{plugin("a", func(b *Builder) error {
		b.Extend("/home", RouteExtension{Actions: map[string]Handle{"more": noop}})
		return nil
	})}}); err != nil {
		t.Fatal(err)
	}
	if _, exists := route.Actions["more"]; exists {
		t.Error("Build changed the caller's route")
	}
}

func TestPluginsShareExtensionsAndStartInDependencyOrder(t *testing.T) {
	var events []string
	lifecycle := func(name string, requires []string, failStart bool) Plugin {
		return testPlugin{name: name, requires: requires, init: func(b *Builder) error {
			b.Extensions(testFileExtension())
			b.OnStart(func(context.Context) error {
				events = append(events, "start "+name)
				if failStart {
					return errors.New("boom")
				}
				return nil
			})
			b.OnStop(func(context.Context) error { events = append(events, "stop "+name); return nil })
			return nil
		}}
	}
	app, err := Build(Config{Root: "/home", Routes: []Route{homeRoute()}, Extensions: []extension.Definition{testFileExtension()},
		Plugins: []Plugin{lifecycle("ui", []string{"store"}, false), lifecycle("store", nil, false)}})
	if err != nil {
		t.Fatal(err)
	}
	if len(app.Extensions()) != 1 {
		t.Fatalf("extension selected by app and two plugins: %d definitions", len(app.Extensions()))
	}
	if err := app.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := app.Start(context.Background()); err == nil {
		t.Error("second Start accepted")
	}
	if err := app.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if want := []string{"start store", "start ui", "stop ui", "stop store"}; !slices.Equal(events, want) {
		t.Fatalf("events %v, want %v", events, want)
	}
	events = nil
	failing, err := Build(Config{Root: "/home", Routes: []Route{homeRoute()}, Plugins: []Plugin{lifecycle("store", nil, false), lifecycle("ui", []string{"store"}, true)}})
	if err != nil {
		t.Fatal(err)
	}
	if err := failing.Start(context.Background()); err == nil || !strings.Contains(err.Error(), "plugin ui failed to start") {
		t.Fatalf("start failure: %v", err)
	}
	if want := []string{"start store", "start ui", "stop store"}; !slices.Equal(events, want) {
		t.Fatalf("rollback events %v, want %v", events, want)
	}
	different := testFileExtension()
	different.Manifest.IOS.Factory = "Other"
	if _, err := Build(Config{Root: "/home", Routes: []Route{homeRoute()}, Extensions: []extension.Definition{testFileExtension()},
		Plugins: []Plugin{testPlugin{name: "a", init: func(b *Builder) error { b.Extensions(different); return nil }}}}); err == nil || !strings.Contains(err.Error(), "different manifests") {
		t.Fatalf("conflicting extension: %v", err)
	}
}
