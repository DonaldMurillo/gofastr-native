package nativeui

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/extension"
	_ "github.com/DonaldMurillo/gofastr-native/internal/localzone"
)

var (
	ErrInvalidRoute   = errors.New("nativeui: invalid local route")
	ErrScreenNotFound = errors.New("nativeui: screen not found")
	ErrUnknownAction  = errors.New("nativeui: unknown action")
	ErrInvalidValues  = errors.New("nativeui: invalid field values")
)

type compiledRoute struct {
	index      int
	segments   []string
	isParam    []bool
	paramKey   []string
	paramCount int
}

// App is an immutable route registry shared by native renderers.
type App struct {
	root          string
	routes        []Route
	literalRoutes map[string]int
	paramRoutes   []compiledRoute
	extensions    *extension.Registry

	plugins     []string
	starts      []lifecycle
	lifecycleMu sync.Mutex
	started     bool
}

// New validates a screen registry. Register literal routes before parameterized
// routes when their patterns overlap. No presentation code is downloaded.
func New(root string, routes ...Route) (*App, error) {
	return NewWithExtensions(root, nil, routes...)
}

// NewWithExtensions explicitly enables compiled acquisition and rendering adapters.
func NewWithExtensions(root string, definitions []extension.Definition, routes ...Route) (*App, error) {
	extensions, err := extension.New(definitions...)
	if err != nil {
		return nil, err
	}
	for _, definition := range extensions.Definitions() {
		if err := CheckCoreCapabilities(definition.Manifest); err != nil {
			return nil, err
		}
	}
	app := &App{
		root:          root,
		routes:        append([]Route(nil), routes...),
		literalRoutes: make(map[string]int, len(routes)),
		extensions:    extensions,
	}
	seen := make(map[string]bool)
	for index, route := range app.routes {
		if !validRoute(route.Path) || route.Screen == nil || seen[route.Path] {
			return nil, fmt.Errorf("nativeui: invalid or duplicate screen %q", route.Path)
		}
		seen[route.Path] = true
		app.indexRoute(index, route.Path)
		actions := make(map[string]Handle, len(route.Actions))
		for name, handle := range route.Actions {
			if !behavior.SafeToken(name) || handle == nil {
				return nil, fmt.Errorf("nativeui: invalid action in %q", route.Path)
			}
			actions[name] = handle
		}
		app.routes[index].Actions = actions
		presentations := make(map[string]Respond, len(route.Presentations))
		for name, respond := range route.Presentations {
			if name == "" || len(name) > 128 || respond == nil {
				return nil, fmt.Errorf("nativeui: invalid presentation continuation in %q", route.Path)
			}
			presentations[name] = respond
		}
		app.routes[index].Presentations = presentations
		fileHandlers := make(map[string]FileRespond, len(route.Files))
		for name, respond := range route.Files {
			if name == "" || len(name) > 128 || respond == nil {
				return nil, fmt.Errorf("nativeui: invalid file continuation in %q", route.Path)
			}
			fileHandlers[name] = respond
		}
		app.routes[index].Files = fileHandlers
		services := make(map[string]ServiceRespond, len(route.Services))
		for name, respond := range route.Services {
			if !behavior.SafeToken(name) || respond == nil {
				return nil, fmt.Errorf("nativeui: invalid service continuation in %q", route.Path)
			}
			services[name] = respond
		}
		app.routes[index].Services = services
	}
	if _, _, err := app.resolve(root, nil); err != nil {
		return nil, err
	}
	return app, nil
}

// Root returns the initial route for a native host.
func (app *App) Root() string { return app.root }

// Extensions returns detached definitions for compiled renderer construction.
func (app *App) Extensions() []extension.Definition { return app.extensions.Definitions() }

// Routes returns registration-ordered metadata, with sorted action IDs.
// Mutating the returned slices does not change the immutable registry.
func (app *App) Routes() []RouteInfo {
	routes := make([]RouteInfo, 0, len(app.routes))
	for _, route := range app.routes {
		routes = append(routes, routeInfo(route))
	}
	return routes
}

// Resolve validates a local destination without invoking application code.
func (app *App) Resolve(destination string) (RouteInfo, error) {
	route, err := app.resolveRouteOnly(destination)
	if err != nil {
		return RouteInfo{}, err
	}
	return routeInfo(route), nil
}

func routeInfo(route Route) RouteInfo {
	info := RouteInfo{Path: route.Path, Actions: make([]string, 0, len(route.Actions))}
	for action := range route.Actions {
		info.Actions = append(info.Actions, action)
	}
	sort.Strings(info.Actions)
	return info
}

// RenderJSON resolves a route and encodes its Go-authored screen for gomobile.
func (app *App) RenderJSON(ctx context.Context, destination, valuesJSON string) (string, error) {
	values, err := decodeValues(valuesJSON)
	if err != nil {
		return "", err
	}
	screen, err := app.Render(ctx, destination, values)
	if err != nil {
		return "", err
	}
	return encode(Response{Version: 1, Screen: &screen})
}

// DispatchJSON invokes only registered Go actions and encodes their effects.
// Business validation and authorization remain inside the application service.
func (app *App) DispatchJSON(ctx context.Context, destination, action, valuesJSON string) (string, error) {
	values, err := decodeValues(valuesJSON)
	if err != nil {
		return "", err
	}
	response, err := app.Dispatch(WithRequiredComposerDraftKey(ctx), destination, action, values)
	if err != nil {
		return "", err
	}
	// Legacy gomobile dispatch has no negotiated contract or complete step
	// to enforce on-device speech before encoding the payload.
	if service := response.Service; service != nil && service.Speech != nil && service.Speech.Policy == speech.RequireOnDevice {
		return "", &ActionError{Code: "unsupported", Message: "Legacy dispatch cannot enforce on-device speech."}
	}
	return encode(response)
}
