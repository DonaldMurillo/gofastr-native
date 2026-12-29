package nativeui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/DonaldMurillo/gofastr-native/extension"
)

// Plugin adds a feature to a nativeui app: Go screens and actions, hooks on
// screens other code owns, action middleware, lifecycle hooks and the native
// extensions it needs. It is ordinary Go compiled into the app: phones cannot
// load code at run time, and the native adapters of its extensions are
// compiled with the app because they are in its import graph.
//
// Init runs once, when the app is built with Build. Everything a plugin does
// goes through the Builder; there are no optional interfaces apart from
// PluginDependencies.
type Plugin interface {
	// Name returns the plugin's unique name, such as "acme.notes".
	Name() string
	// Init declares what the plugin contributes.
	Init(*Builder) error
}

// PluginDependencies is implemented by a plugin that needs other plugins to
// be initialised and started before it.
type PluginDependencies interface {
	Requires() []string
}

// ActionInfo identifies the action an ActionMiddleware wraps.
type ActionInfo struct {
	// Route is the registered route pattern, such as "/items/{id}".
	Route string
	// Action is the action ID.
	Action string
	// Owner is the plugin that registered the action, or "" for the app.
	Owner string
}

// ActionMiddleware wraps an action's handler. It runs once per action when
// the app is built; the returned Handle runs for every dispatch.
type ActionMiddleware func(ActionInfo, Handle) Handle

// ScreenDecorator changes a screen after its route rendered it: add toolbar
// actions, components or text. Actions it adds must have handlers on the
// route (see RouteExtension), and components need their extension selected,
// or rendering fails exactly as it would for the route's own screen.
type ScreenDecorator func(context.Context, Request, Screen) (Screen, error)

// RouteExtension attaches to a route registered by the app or by another
// plugin. Handler maps are merged into the route; an ID the route already has
// is a conflict. Decorate runs after the route renders.
type RouteExtension struct {
	Actions       map[string]Handle
	Presentations map[string]Respond
	Files         map[string]FileRespond
	Services      map[string]ServiceRespond
	Decorate      ScreenDecorator
}

// AllRoutes as a RouteExtension path decorates every route. It cannot add
// handlers.
const AllRoutes = "*"

// Builder collects one plugin's contributions during Init.
type Builder struct {
	plugin     string
	routes     []Route
	extensions []extension.Definition
	attached   []attachment
	middleware []ActionMiddleware
	starts     []func(context.Context) error
	stops      []func(context.Context) error
}

type actionKey struct{ path, action string }

type attachment struct {
	path      string
	extension RouteExtension
}

// Plugin returns the name of the plugin being initialised.
func (builder *Builder) Plugin() string { return builder.plugin }

// Routes adds screens the plugin owns.
func (builder *Builder) Routes(routes ...Route) { builder.routes = append(builder.routes, routes...) }

// Extensions selects compiled native extensions the plugin needs. Two
// plugins may select the same extension; a different definition under the
// same name is a conflict.
func (builder *Builder) Extensions(definitions ...extension.Definition) {
	builder.extensions = append(builder.extensions, definitions...)
}

// Extend attaches handlers and a screen decorator to the route registered
// with exactly path, or decorates every route when path is AllRoutes.
func (builder *Builder) Extend(path string, extension RouteExtension) {
	builder.attached = append(builder.attached, attachment{path, extension})
}

// UseAction wraps every action in the app, including other plugins' actions.
// Middleware runs in plugin order; the first registered is outermost.
func (builder *Builder) UseAction(middleware ActionMiddleware) {
	builder.middleware = append(builder.middleware, middleware)
}

// OnStart runs when the app's host calls App.Start, after the starts of the
// plugins this one requires.
func (builder *Builder) OnStart(start func(context.Context) error) {
	builder.starts = append(builder.starts, start)
}

// OnStop runs when the host calls App.Stop, in reverse start order.
func (builder *Builder) OnStop(stop func(context.Context) error) {
	builder.stops = append(builder.stops, stop)
}

// Config describes an app built from its own routes and plugins.
type Config struct {
	// Root is the first route the app shows.
	Root string
	// Routes are the app's own screens; they come before plugin routes.
	Routes []Route
	// Extensions are native extensions the app selects itself.
	Extensions []extension.Definition
	// Plugins are initialised in dependency order, otherwise in this order.
	Plugins []Plugin
}

// Build initialises the plugins and returns the app. It fails, naming the
// owners, on duplicate plugins, missing or cyclic dependencies, duplicate
// routes or handler IDs, conflicting extensions, and attachments to routes
// that do not exist.
func Build(config Config) (*App, error) {
	ordered, err := orderPlugins(config.Plugins)
	if err != nil {
		return nil, err
	}
	routes := append([]Route(nil), config.Routes...)
	owners := make(map[string]string, len(routes))
	for _, route := range routes {
		owners[route.Path] = ""
	}
	definitions := append([]extension.Definition(nil), config.Extensions...)
	var builders []*Builder
	for _, plugin := range ordered {
		builder := &Builder{plugin: plugin.Name()}
		if err := plugin.Init(builder); err != nil {
			return nil, fmt.Errorf("nativeui: plugin %s: %w", plugin.Name(), err)
		}
		for _, route := range builder.routes {
			if owner, exists := owners[route.Path]; exists {
				return nil, fmt.Errorf("nativeui: plugin %s registers route %q, which %s already registered", plugin.Name(), route.Path, describeOwner(owner))
			}
			owners[route.Path] = plugin.Name()
			routes = append(routes, route)
		}
		definitions = append(definitions, builder.extensions...)
		builders = append(builders, builder)
	}
	if definitions, err = mergeDefinitions(definitions); err != nil {
		return nil, err
	}
	// Copy handler maps before attaching, so callers' route values are not changed.
	for index := range routes {
		routes[index].Actions = cloneHandlers(routes[index].Actions)
		routes[index].Presentations = cloneHandlers(routes[index].Presentations)
		routes[index].Files = cloneHandlers(routes[index].Files)
		routes[index].Services = cloneHandlers(routes[index].Services)
	}
	actionOwners := map[actionKey]string{}
	for _, route := range routes {
		for action := range route.Actions {
			actionOwners[actionKey{route.Path, action}] = owners[route.Path]
		}
	}
	for _, builder := range builders {
		for _, attached := range builder.attached {
			if err := attach(routes, actionOwners, owners, builder.plugin, attached); err != nil {
				return nil, err
			}
		}
	}
	for _, builder := range slices.Backward(builders) {
		for _, middleware := range slices.Backward(builder.middleware) {
			for index := range routes {
				for action, handle := range routes[index].Actions {
					info := ActionInfo{Route: routes[index].Path, Action: action, Owner: actionOwners[actionKey{routes[index].Path, action}]}
					wrapped := middleware(info, handle)
					if wrapped == nil {
						return nil, fmt.Errorf("nativeui: plugin %s: action middleware returned nil for %s %q", builder.plugin, info.Route, action)
					}
					routes[index].Actions[action] = wrapped
				}
			}
		}
	}
	app, err := NewWithExtensions(config.Root, definitions, routes...)
	if err != nil {
		return nil, err
	}
	for _, builder := range builders {
		app.plugins = append(app.plugins, builder.plugin)
		app.starts = append(app.starts, lifecycle{builder.plugin, builder.starts, builder.stops})
	}
	return app, nil
}

func describeOwner(owner string) string {
	if owner == "" {
		return "the app"
	}
	return "plugin " + owner
}

func cloneHandlers[T any](handlers map[string]T) map[string]T {
	result := make(map[string]T, len(handlers))
	for name, handler := range handlers {
		result[name] = handler
	}
	return result
}

// attach merges one RouteExtension into the routes it names.
func attach(routes []Route, actionOwners map[actionKey]string, owners map[string]string, plugin string, attached attachment) error {
	extension := attached.extension
	if attached.path == AllRoutes {
		if len(extension.Actions)+len(extension.Presentations)+len(extension.Files)+len(extension.Services) != 0 {
			return fmt.Errorf("nativeui: plugin %s: Extend(AllRoutes) can only decorate screens, not add handlers", plugin)
		}
		if extension.Decorate == nil {
			return nil
		}
		for index := range routes {
			routes[index].Screen = decorate(routes[index].Screen, extension.Decorate)
		}
		return nil
	}
	index := slices.IndexFunc(routes, func(route Route) bool { return route.Path == attached.path })
	if index < 0 {
		return fmt.Errorf("nativeui: plugin %s extends route %q, which no app route or plugin registers", plugin, attached.path)
	}
	route := &routes[index]
	if err := mergeHandlers(route.Actions, extension.Actions, "action", route.Path, plugin, func(action string) string {
		return actionOwners[actionKey{route.Path, action}]
	}); err != nil {
		return err
	}
	for action := range extension.Actions {
		actionOwners[actionKey{route.Path, action}] = plugin
	}
	owner := func(string) string { return owners[route.Path] }
	if err := mergeHandlers(route.Presentations, extension.Presentations, "presentation continuation", route.Path, plugin, owner); err != nil {
		return err
	}
	if err := mergeHandlers(route.Files, extension.Files, "file continuation", route.Path, plugin, owner); err != nil {
		return err
	}
	if err := mergeHandlers(route.Services, extension.Services, "service continuation", route.Path, plugin, owner); err != nil {
		return err
	}
	if extension.Decorate != nil {
		route.Screen = decorate(route.Screen, extension.Decorate)
	}
	return nil
}

func mergeHandlers[T any](into, from map[string]T, kind, path, plugin string, owner func(string) string) error {
	for _, name := range slices.Sorted(maps.Keys(from)) {
		handler := from[name]
		if _, exists := into[name]; exists {
			return fmt.Errorf("nativeui: plugin %s adds %s %q to %s, which %s already defines", plugin, kind, name, path, describeOwner(owner(name)))
		}
		into[name] = handler
	}
	return nil
}

func decorate(render Render, decorator ScreenDecorator) Render {
	if render == nil {
		return nil
	}
	return func(ctx context.Context, request Request) (Screen, error) {
		screen, err := render(ctx, request)
		if err != nil {
			return screen, err
		}
		return decorator(ctx, request, screen)
	}
}

// mergeDefinitions drops repeated selections of one extension and rejects
// two different definitions under the same name.
func mergeDefinitions(definitions []extension.Definition) ([]extension.Definition, error) {
	var result []extension.Definition
	seen := map[string][]byte{}
	for _, definition := range definitions {
		manifest, _ := json.Marshal(definition.Manifest)
		if previous, exists := seen[definition.Manifest.Name]; exists {
			if string(previous) != string(manifest) {
				return nil, fmt.Errorf("nativeui: extension %s is selected twice with different manifests; use one version", definition.Manifest.Name)
			}
			continue
		}
		seen[definition.Manifest.Name] = manifest
		result = append(result, definition)
	}
	return result, nil
}

// orderPlugins returns plugins with every dependency before its dependents,
// keeping the given order otherwise.
func orderPlugins(plugins []Plugin) ([]Plugin, error) {
	byName := map[string]Plugin{}
	for _, plugin := range plugins {
		if plugin == nil {
			return nil, errors.New("nativeui: nil plugin")
		}
		name := plugin.Name()
		if name == "" || len(name) > 128 {
			return nil, fmt.Errorf("nativeui: plugin name %q must be 1 to 128 characters", name)
		}
		if _, exists := byName[name]; exists {
			return nil, fmt.Errorf("nativeui: plugin %s is registered twice", name)
		}
		byName[name] = plugin
	}
	var ordered []Plugin
	state := map[string]int{} // 1 visiting, 2 done
	var visit func(Plugin, []string) error
	visit = func(plugin Plugin, path []string) error {
		name := plugin.Name()
		switch state[name] {
		case 2:
			return nil
		case 1:
			return fmt.Errorf("nativeui: plugin dependency cycle: %v", append(path, name))
		}
		state[name] = 1
		if dependent, ok := plugin.(PluginDependencies); ok {
			for _, required := range dependent.Requires() {
				dependency, exists := byName[required]
				if !exists {
					return fmt.Errorf("nativeui: plugin %s requires plugin %s, which is not registered", name, required)
				}
				if err := visit(dependency, append(path, name)); err != nil {
					return err
				}
			}
		}
		state[name] = 2
		ordered = append(ordered, plugin)
		return nil
	}
	for _, plugin := range plugins {
		if err := visit(plugin, nil); err != nil {
			return nil, err
		}
	}
	return ordered, nil
}

type lifecycle struct {
	plugin string
	starts []func(context.Context) error
	stops  []func(context.Context) error
}

// Plugins returns the app's plugin names in initialisation order.
func (app *App) Plugins() []string { return append([]string(nil), app.plugins...) }

// Start runs the plugins' OnStart hooks in dependency order. If one fails,
// the plugins already started are stopped in reverse order and the error is
// returned; the failing plugin's own OnStop hooks do not run. Call it from the bind package's Start before serving screens; an
// app without plugins can skip it.
func (app *App) Start(ctx context.Context) error {
	app.lifecycleMu.Lock()
	defer app.lifecycleMu.Unlock()
	if app.started {
		return errors.New("nativeui: app already started")
	}
	for index, plugin := range app.starts {
		for _, start := range plugin.starts {
			if err := start(ctx); err != nil {
				failure := fmt.Errorf("nativeui: plugin %s failed to start: %w", plugin.plugin, err)
				return errors.Join(failure, stopPlugins(ctx, app.starts[:index]))
			}
		}
	}
	app.started = true
	return nil
}

// Stop runs the plugins' OnStop hooks in reverse start order and returns
// every error. It is a no-op when the app is not started.
func (app *App) Stop(ctx context.Context) error {
	app.lifecycleMu.Lock()
	defer app.lifecycleMu.Unlock()
	if !app.started {
		return nil
	}
	app.started = false
	return stopPlugins(ctx, app.starts)
}

func stopPlugins(ctx context.Context, plugins []lifecycle) error {
	var failures []error
	for _, plugin := range slices.Backward(plugins) {
		for _, stop := range slices.Backward(plugin.stops) {
			if err := stop(ctx); err != nil {
				failures = append(failures, fmt.Errorf("nativeui: plugin %s failed to stop: %w", plugin.plugin, err))
			}
		}
	}
	return errors.Join(failures...)
}
