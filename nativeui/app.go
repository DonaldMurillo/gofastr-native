package nativeui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/extension"
	_ "github.com/DonaldMurillo/gofastr-native/internal/localzone"
	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

var (
	ErrInvalidRoute   = errors.New("nativeui: invalid local route")
	ErrScreenNotFound = errors.New("nativeui: screen not found")
	ErrUnknownAction  = errors.New("nativeui: unknown action")
	ErrInvalidValues  = errors.New("nativeui: invalid field values")
)

// App is an immutable route registry shared by native renderers.
type App struct {
	root       string
	routes     []Route
	extensions *extension.Registry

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
	app := &App{root: root, routes: append([]Route(nil), routes...), extensions: extensions}
	seen := make(map[string]bool)
	for index, route := range app.routes {
		if !validRoute(route.Path) || route.Screen == nil || seen[route.Path] {
			return nil, fmt.Errorf("nativeui: invalid or duplicate screen %q", route.Path)
		}
		seen[route.Path] = true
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
	route, _, err := app.resolve(destination, nil)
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
	response, err := app.Dispatch(ctx, destination, action, values)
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

// Dispatch invokes a registered action directly and validates its effects.
// Errors preserve the application's original wrapping chain.
func (app *App) Dispatch(ctx context.Context, destination, action string, values map[string]string) (Response, error) {
	return app.dispatch(ctx, destination, action, values, nil, true)
}

func (app *App) dispatch(ctx context.Context, destination, action string, values map[string]string, previous *Screen, submitSecure bool) (Response, error) {
	route, request, err := app.resolve(destination, values)
	if err != nil {
		return Response{}, err
	}
	handle := route.Actions[action]
	if handle == nil {
		if previous != nil {
			return Response{}, unavailableAction(action)
		}
		return Response{}, fmt.Errorf("%w %q", ErrUnknownAction, action)
	}
	screen, request, err := app.actionRequest(ctx, destination, action, request.Values, previous, submitSecure)
	if err != nil {
		return Response{}, err
	}
	result, err := handle(ctx, request)
	if err != nil {
		return Response{}, err
	}
	if screen.isReorderAction(action) && result != (Result{Announcement: result.Announcement}) {
		return Response{}, errors.New("nativeui: list reorder can only return an announcement")
	}
	if result.Saved != nil && screen.Form != nil {
		saved := *result.Saved
		saved.Values = map[string]string(editorValues(screen, request.Values))
		for key, value := range result.Saved.Values {
			saved.Values[key] = value
		}
		omitSecureValues(screen, saved.Values)
		if previous != nil {
			omitSecureValues(*previous, saved.Values)
		}
		result.Saved = &saved
	}
	if result.Service != nil && result.Service.Print != nil {
		definition, err := availableAction(screen, action, request.Values)
		if err != nil || definition.Commit {
			return Response{}, errors.New("nativeui: printing requires a non-committing action")
		}
	}
	if result.Service != nil && result.Service.SavePhoto != nil {
		definition, err := availableAction(screen, action, request.Values)
		if err != nil || definition.Commit {
			return Response{}, errors.New("nativeui: photo save requires a non-committing action")
		}
	}
	if result.Service != nil && result.Service.StatusBar != nil {
		definition, err := availableAction(screen, action, request.Values)
		if err != nil || definition.Commit {
			return Response{}, errors.New("nativeui: status-bar appearance requires a non-committing action")
		}
	}
	if result.Service != nil && result.Service.StoreReview != nil {
		definition, err := availableAction(screen, action, request.Values)
		if err != nil || definition.Commit {
			return Response{}, errors.New("nativeui: store review requires a non-committing action")
		}
	}
	if result.Service != nil && result.Service.AudioRoute != nil {
		definition, err := availableAction(screen, action, request.Values)
		if err != nil || definition.Commit {
			return Response{}, errors.New("nativeui: audio route selection requires a non-committing action")
		}
	}
	if result.Service != nil && result.Service.Orientation != nil {
		definition, err := availableAction(screen, action, request.Values)
		if err != nil || definition.Commit {
			return Response{}, errors.New("nativeui: orientation requires a non-committing action")
		}
	}
	if result.Service != nil && result.Service.NFC != nil {
		definition, err := availableAction(screen, action, request.Values)
		if err != nil || definition.Commit {
			return Response{}, errors.New("nativeui: NFC requires a non-committing action")
		}
	}
	if result.Service != nil && result.Service.Passkey != nil {
		definition, err := availableAction(screen, action, request.Values)
		if err != nil || definition.Commit {
			return Response{}, errors.New("nativeui: passkey requests require a non-committing action")
		}
	}
	if hasWidgetActions(result.Service) {
		definition, err := availableAction(screen, action, request.Values)
		if err != nil || definition.Commit {
			return Response{}, errors.New("nativeui: widget actions require a non-committing action")
		}
	}
	if result.Service != nil && result.Service.BluetoothLE != nil {
		definition, err := availableAction(screen, action, request.Values)
		if err != nil || definition.Commit {
			return Response{}, errors.New("nativeui: Bluetooth LE requires a non-committing action")
		}
	}
	if result.Service != nil && result.Service.MediaControls != nil {
		definition, err := availableAction(screen, action, request.Values)
		if err != nil || definition.Commit {
			return Response{}, errors.New("nativeui: media controls require a non-committing action")
		}
	}
	if result.Files != nil && result.Files.isBookmark() {
		definition, err := availableAction(screen, action, request.Values)
		if err != nil || definition.Commit {
			return Response{}, errors.New("nativeui: document bookmarks require a non-committing action")
		}
	}
	if result.Files != nil && result.Files.FolderPick != nil {
		definition, err := availableAction(screen, action, request.Values)
		if err != nil || definition.Commit {
			return Response{}, errors.New("nativeui: folder import requires a non-committing action")
		}
	}
	if result.Files != nil && result.Files.MediaPick != nil {
		definition, err := availableAction(screen, action, request.Values)
		if err != nil || definition.Commit {
			return Response{}, errors.New("nativeui: media pick requires a non-committing action")
		}
	}
	form := screen.Form
	if previous != nil {
		form = previous.Form
	}
	return app.result(ctx, route, result, form, true)
}

func (app *App) actionRequest(ctx context.Context, destination, action string, values map[string]string, previous *Screen, submitSecure bool) (Screen, Request, error) {
	_, request, err := app.resolve(destination, values)
	if err != nil {
		return Screen{}, Request{}, err
	}
	var query map[string]string
	if previous != nil {
		query = authorizedQuery(*previous)
	}
	screen, err := app.Render(ctx, destination, query)
	if err != nil {
		return Screen{}, Request{}, err
	}
	if previous != nil && previous.isReorderAction(action) != screen.isReorderAction(action) {
		return Screen{}, Request{}, unavailableAction(action)
	}
	request.Values, _, err = submittedComponents(screen, action, request.Values, submitSecure)
	if previous != nil && errors.Is(err, ErrUnknownAction) {
		err = unavailableAction(action)
	}
	if err == nil {
		_, request, err = app.resolve(destination, request.Values)
	}
	baseline := screen.Form
	if previous != nil {
		baseline = previous.Form
	}
	if baseline != nil {
		request.Baseline = make(map[string]string)
		for _, field := range baseline.Fields {
			if field.Kind != FieldSecureText {
				request.Baseline[field.Key] = field.Value
			}
		}
	}
	request.Viewport = viewportFrom(ctx)
	return screen, request, err
}

func unavailableAction(action string) *ActionError {
	return &ActionError{Code: "forbidden", Message: "This action is no longer available.", Fields: map[string]string{"action": "Choose an action on the current screen."}, Err: fmt.Errorf("%w %q", ErrUnknownAction, action)}
}

func (app *App) result(ctx context.Context, route Route, result Result, form *Form, explicitAction bool) (Response, error) {
	if result.DraftAppend != nil {
		return Response{}, errors.New("nativeui: a draft append requires a completed contact picker")
	}
	response := Response{Version: 1, Result: result}
	if result.Service != nil {
		if err := result.Service.Validate(); err != nil {
			return Response{}, err
		}
		if result.Service.Extension != nil {
			if err := app.extensions.ValidateService(*result.Service.Extension); err != nil {
				return Response{}, err
			}
		}
		if route.Services[result.Service.ID] == nil {
			return Response{}, errors.New("nativeui: service continuation is not registered")
		}
		if result.Files != nil || result.Presentation != nil || result.Navigation != nil || result.Share != "" {
			return Response{}, errors.New("nativeui: a service cannot compete with another foreground effect")
		}
		if result.Service.Print != nil && (!explicitAction || result.Saved != nil || result.ClearDraft) {
			return Response{}, errors.New("nativeui: printing requires an explicit action that preserves the screen and editor")
		}
		if result.Service.Share != nil && len(result.Service.Share.StreamFiles) != 0 && (!explicitAction || result.Saved != nil || result.ClearDraft) {
			return Response{}, errors.New("nativeui: streamed file sharing requires an explicit action that preserves the screen and editor")
		}
		if result.Service.SavePhoto != nil && (result.Saved != nil || result.ClearDraft) {
			return Response{}, errors.New("nativeui: photo save requires an action that preserves the screen and editor")
		}
		if result.Service.StatusBar != nil && (!explicitAction || result.Saved != nil || result.ClearDraft) {
			return Response{}, errors.New("nativeui: status-bar appearance requires an explicit action that preserves the editor")
		}
		if result.Service.StoreReview != nil && (!explicitAction || result.Saved != nil || result.ClearDraft) {
			return Response{}, errors.New("nativeui: store review requires an explicit action that preserves the screen and editor")
		}
		if result.Service.AudioRoute != nil && (!explicitAction || result.Saved != nil || result.ClearDraft) {
			return Response{}, errors.New("nativeui: audio route selection requires an explicit action that preserves the screen and editor")
		}
		if result.Service.Orientation != nil && (!explicitAction || result.Saved != nil || result.ClearDraft) {
			return Response{}, errors.New("nativeui: orientation requires an explicit action that preserves the screen and editor")
		}
		if result.Service.MediaControls != nil && (!explicitAction || result.Saved != nil || result.ClearDraft) {
			return Response{}, errors.New("nativeui: media controls require an explicit action that preserves the screen and editor")
		}
		if result.Service.BluetoothLE != nil && (!explicitAction || result.Saved != nil || result.ClearDraft) {
			return Response{}, errors.New("nativeui: Bluetooth LE requires an explicit action that preserves the screen and editor")
		}
		if hasWidgetActions(result.Service) && (result.Saved != nil || result.ClearDraft) {
			return Response{}, errors.New("nativeui: widget actions require an action that preserves the editor")
		}
		if result.Service.Widget != nil && result.Service.Widget.Snapshot != nil {
			if _, err := app.Resolve(result.Service.Widget.Snapshot.Route); err != nil {
				return Response{}, err
			}
			for _, action := range result.Service.Widget.Snapshot.Actions {
				if _, err := app.Resolve(action.Route); err != nil {
					return Response{}, err
				}
			}
		}
		if result.Service.NFC != nil && (!explicitAction || result.Saved != nil || result.ClearDraft) {
			return Response{}, errors.New("nativeui: NFC requires an explicit action that preserves the screen and editor")
		}
		if result.Service.Passkey != nil && (result.Saved != nil || result.ClearDraft) {
			return Response{}, errors.New("nativeui: passkey requests cannot commit or clear editor state")
		}
		if result.Service.Notification != nil {
			if result.Service.Notification.Route != "" {
				if _, err := app.Resolve(result.Service.Notification.Route); err != nil {
					return Response{}, err
				}
			}
			for _, action := range result.Service.Notification.Actions {
				if _, err := app.Resolve(action.Route); err != nil {
					return Response{}, err
				}
			}
		}
		response.Service = cloneService(result.Service)
		if source := result.Service.OCR; source != nil {
			// Keep the snapshot with the action until the runtime admits it.
			response.Service.OCR.Image = source.Image
			response.Service.OCR.Image.Data = slices.Clone(source.Image.Data)
		}
		if source := result.Service.Share; source != nil && len(source.StreamFiles) != 0 {
			// Keep the validated snapshot handles with the action until the runtime admits or refuses it.
			response.Service.Share.StreamFiles = slices.Clone(source.StreamFiles)
		}
	}
	if result.Files != nil {
		if err := validateFiles(*result.Files, route.Files, app.extensions); err != nil {
			return Response{}, err
		}
		if result.Presentation != nil || result.Navigation != nil || result.Share != "" {
			return Response{}, errors.New("nativeui: file operations cannot compete with other presentations")
		}
		if result.Files.isBookmark() && (!explicitAction || result.Saved != nil || result.ClearDraft) {
			return Response{}, errors.New("nativeui: document bookmarks require an explicit action that preserves the editor")
		}
		if result.Files.DocumentScan != nil {
			if !explicitAction || result.Saved != nil || result.ClearDraft {
				return Response{}, errors.New("nativeui: document scanning requires an explicit action that preserves the screen and editor")
			}
			frozen, scan := *result.Files, *result.Files.DocumentScan
			frozen.DocumentScan = &scan
			response.Files = &frozen
		}
		if result.Files.FolderPick != nil {
			if !explicitAction || result.Saved != nil || result.ClearDraft {
				return Response{}, errors.New("nativeui: folder import requires an explicit action that preserves the screen and editor")
			}
			frozen, pick := *result.Files, *result.Files.FolderPick
			pick.Extensions = slices.Clone(pick.Extensions)
			frozen.FolderPick = &pick
			response.Files = &frozen
		}
		if result.Files.MediaPick != nil {
			if !explicitAction || result.Saved != nil || result.ClearDraft {
				return Response{}, errors.New("nativeui: media pick requires an explicit action that preserves the screen and editor")
			}
			frozen, pick := *result.Files, *result.Files.MediaPick
			pick.Kinds = slices.Clone(pick.Kinds)
			frozen.MediaPick = &pick
			response.Files = &frozen
		}
		if result.Files.Extension != nil {
			frozen, operation := *result.Files, *result.Files.Extension
			frozen.Extension = &operation
			response.Files = &frozen
		}
		if result.Files.StreamPick != nil {
			frozen, pick := *result.Files, *result.Files.StreamPick
			pick.Extensions = slices.Clone(pick.Extensions)
			frozen.StreamPick = &pick
			response.Files = &frozen
		}
		if result.Files.StreamExport != nil {
			frozen, export := *result.Files, *result.Files.StreamExport
			frozen.StreamExport = &export
			response.Files = &frozen
		}
		if result.Files.PickBookmark != nil {
			frozen, pick := *result.Files, *result.Files.PickBookmark
			pick.Extensions = slices.Clone(pick.Extensions)
			frozen.PickBookmark = &pick
			response.Files = &frozen
		}
		if result.Files.ReopenBookmark != nil {
			frozen, reopen := *result.Files, *result.Files.ReopenBookmark
			frozen.ReopenBookmark = &reopen
			response.Files = &frozen
		}
		if result.Files.ForgetBookmark != nil {
			frozen, forget := *result.Files, *result.Files.ForgetBookmark
			frozen.ForgetBookmark = &forget
			response.Files = &frozen
		}
		if result.Files.ListBookmarks != nil {
			frozen, list := *result.Files, *result.Files.ListBookmarks
			frozen.ListBookmarks = &list
			response.Files = &frozen
		}
	}
	if result.Presentation != nil {
		if err := validatePresentation(*result.Presentation, route.Presentations); err != nil {
			return Response{}, err
		}
		if result.Navigation != nil || result.Share != "" {
			return Response{}, errors.New("nativeui: a presentation cannot compete with navigation or sharing")
		}
	}
	if result.ComposerInsert != nil {
		ins := *result.ComposerInsert
		if strings.TrimSpace(ins.Text) == "" || !uitext.Multiline(ins.Text, 4096) {
			return Response{}, errors.New("nativeui: invalid composer insert text")
		}
		if ins.TokenLabel != "" && (strings.TrimSpace(ins.TokenLabel) == "" || !uitext.Plain(ins.TokenLabel, 96)) {
			return Response{}, errors.New("nativeui: invalid composer insert tokenLabel")
		}
		if ins.Tint != "" && !validHexColorRGB(ins.Tint) {
			return Response{}, fmt.Errorf("nativeui: invalid composer insert tint %q", ins.Tint)
		}
		response.ComposerInsert = &ins
	}
	if result.Saved != nil {
		if form != nil {
			for _, field := range form.Fields {
				value, present := result.Saved.Values[field.Key]
				if present && field.Kind == "slider" &&
					(fieldValueError(field, value, false) != "" || field.Disabled && value != field.Value) {
					return Response{}, fmt.Errorf("nativeui: invalid saved slider value for %q", field.Key)
				}
			}
		}
		if _, err := app.Resolve(result.Saved.Route); err != nil {
			return Response{}, err
		}
		if _, _, err := app.resolve(result.Saved.Route, result.Saved.Values); err != nil {
			return Response{}, err
		}
	}
	if result.Navigation != nil {
		switch result.Navigation.Kind {
		case "push", "sheet":
			screen, err := app.Render(ctx, result.Navigation.Route, nil)
			if err != nil {
				return Response{}, err
			}
			response.Screen = &screen
		case "pop", "dismiss":
			if result.Navigation.Route != "" {
				if _, err := app.Resolve(result.Navigation.Route); err != nil {
					return Response{}, err
				}
			}
		default:
			return Response{}, errors.New("nativeui: unsupported navigation")
		}
	}
	return response, nil
}

// Render resolves and validates a screen without a JSON encode/decode boundary.
func (app *App) Render(ctx context.Context, destination string, values map[string]string) (Screen, error) {
	route, request, err := app.resolve(destination, values)
	if err != nil {
		return Screen{}, err
	}
	request.Viewport = viewportFrom(ctx)
	screen, err := route.Screen(ctx, request)
	if err != nil {
		return Screen{}, err
	}
	screen.Route, screen.Values = request.Route, request.Values
	if screen.Protection != nil {
		if screen.Protection.LockRoute == screen.Route {
			return Screen{}, definitionAt(route.Path, "protection", errors.New("nativeui: a protected screen needs a separate lock route"))
		}
		if _, err := app.Resolve(screen.Protection.LockRoute); err != nil {
			return Screen{}, definitionAt(route.Path, "protection", err)
		}
		if screen.Form != nil && screen.Form.Draft != nil {
			return Screen{}, definitionAt(route.Path, "protection", errors.New("nativeui: protected forms cannot persist drafts"))
		}
		screen.Requires = append(append([]Requirement(nil), screen.Requires...), Requirement{Capability: CapabilityPrivacy})
	}
	if screen.Live != nil && (route.Watch == nil || !validDataVersion(screen.Live.Version)) {
		return Screen{}, definitionAt(route.Path, "live", errors.New("nativeui: a live screen requires a bounded version and watch handler"))
	}
	if _, exists := request.Values["row"]; exists {
		return Screen{}, invalidComponents(map[string]string{"row": "Row IDs may only be submitted to a declared row action."})
	}
	if screen.List != nil && screen.List.Rows == nil {
		list := *screen.List
		list.Rows = []Row{}
		screen.List = &list
	}
	if screen.Table != nil && screen.Table.Rows == nil {
		table := *screen.Table
		table.Rows = []TableRow{}
		screen.Table = &table
	}
	if screen.Composer != nil {
		composer := *screen.Composer
		if composer.ValueKey == "" {
			composer.ValueKey = "body"
		}
		if strings.TrimSpace(composer.SendLabel) == "" {
			composer.SendLabel = "Send"
		}
		if composer.MaxLength == 0 {
			composer.MaxLength = DefaultComposerMaxLength
		}
		composer.LeadingActions = cloneComposerActions(composer.LeadingActions)
		composer.TrailingActions = cloneComposerActions(composer.TrailingActions)
		if composer.Header != nil {
			header := cloneView(*composer.Header)
			composer.Header = &header
		}
		if len(composer.Triggers) > 0 {
			triggers := make([]ComposerTrigger, len(composer.Triggers))
			for i, trig := range composer.Triggers {
				if len(trig.Items) > 0 {
					items := make([]ComposerTriggerItem, len(trig.Items))
					for j, item := range trig.Items {
						item.Values = maps.Clone(item.Values)
						items[j] = item
					}
					trig.Items = items
				}
				triggers[i] = trig
			}
			composer.Triggers = triggers
		}
		if composer.Edit != nil {
			edit := *composer.Edit
			edit.Content = slices.Clone(edit.Content)
			composer.Edit = &edit
		}
		screen.Composer = &composer
	}
	if screen.ScrollTo != nil {
		target := *screen.ScrollTo
		screen.ScrollTo = &target
	}
	if screen.LoadEarlier != nil {
		hook := *screen.LoadEarlier
		hook.Values = maps.Clone(hook.Values)
		screen.LoadEarlier = &hook
	}
	if err := validateScreen(screen, route.Actions); err != nil {
		return Screen{}, definitionAt(route.Path, "screen", err)
	}
	for _, action := range screen.Actions {
		if action.WindowRoute == "" {
			continue
		}
		target, err := app.Resolve(action.WindowRoute)
		if err != nil || target.Path != action.WindowRoute || strings.ContainsAny(target.Path, "{}") {
			return Screen{}, definitionAt(route.Path, "actions", fmt.Errorf("nativeui: action %q requires a registered literal window route", action.ID))
		}
	}
	if contract, ok := RendererContract(ctx); !ok || contract.Capabilities[CapabilitySecondaryWindows] != SupportAvailable {
		hideWindowActions(&screen)
	}
	if screen.Progress != nil {
		progress := *screen.Progress
		screen.Progress = &progress
		screen.Requires = append(slices.DeleteFunc(slices.Clone(screen.Requires), func(requirement Requirement) bool {
			return requirement.Capability == CapabilityProgress
		}), Requirement{Capability: CapabilityProgress})
	}
	if screen.List != nil {
		for _, row := range screen.List.OrderedRows() {
			if row.Destination == "" && (row.Disabled || screen.List.ReorderAction != "" || screen.List.Selection != nil || len(row.LeadingActions)+len(row.TrailingActions) != 0) {
				continue
			}
			if _, err := app.Resolve(row.Destination); err != nil {
				return Screen{}, definitionAt(route.Path, "row-destination", fmt.Errorf("nativeui: invalid row destination: %w", err))
			}
		}
	}
	if table := screen.Table; table != nil {
		for _, row := range table.Rows {
			if row.Destination != "" {
				if _, err := app.Resolve(row.Destination); err != nil {
					return Screen{}, definitionAt(route.Path, "row-destination", fmt.Errorf("nativeui: invalid table row destination: %w", err))
				}
			}
		}
	}
	if err := app.validateRenderingComponents(&screen, route.Actions); err != nil {
		return Screen{}, definitionAt(route.Path, "components", err)
	}
	if screen.Video != nil {
		player := *screen.Video
		screen.Video = &player
		screen.requireAvailable(CapabilityVideo)
	}
	if screen.Table != nil {
		screen.requireAvailable(CapabilityTable)
	}
	if screen.Form != nil {
		for _, field := range screen.Form.Fields {
			switch field.Kind {
			case "number":
				screen.requireAvailable(CapabilityNumberField)
			case "slider":
				screen.requireAvailable(CapabilitySlider)
			}
		}
	}
	if screen.List != nil && len(screen.List.Sections) != 0 {
		screen.requireAvailable(CapabilitySectionedList)
	}
	if screen.Form != nil && slices.ContainsFunc(screen.Form.Fields, func(field Field) bool { return field.Kind == FieldSecureText }) {
		screen.requireAvailable(CapabilitySecureTextField)
		for _, field := range screen.Form.Fields {
			if _, supplied := screen.Values[field.Key]; field.Kind == FieldSecureText && supplied {
				return Screen{}, invalidComponents(map[string]string{field.Key: "Submit this field with an action."})
			}
		}
	}
	if screen.RichText != nil {
		screen.RichText = slices.Clone(screen.RichText)
		screen.requireAvailable(CapabilityRichText)
	}
	if screen.View != nil {
		var dests []string
		viewDestinations(*screen.View, &dests)
		for _, dest := range dests {
			if _, err := app.Resolve(dest); err != nil {
				return Screen{}, definitionAt(route.Path, "view", fmt.Errorf("nativeui: invalid view destination: %w", err))
			}
		}
		screen.requireAvailable(CapabilityView)
	}
	if screen.Composer != nil && screen.Composer.Header != nil {
		var dests []string
		viewDestinations(*screen.Composer.Header, &dests)
		for _, dest := range dests {
			if _, err := app.Resolve(dest); err != nil {
				return Screen{}, definitionAt(route.Path, "composer", fmt.Errorf("nativeui: invalid composer header destination: %w", err))
			}
		}
	}
	if screen.List != nil && screen.List.Grid != nil {
		screen.requireAvailable(CapabilityGrid)
	}
	if err := app.validateTabs(screen); err != nil {
		return Screen{}, definitionAt(route.Path, "tabs", err)
	}
	for _, preview := range screen.Images {
		if preview.Destination != "" {
			if _, err := app.Resolve(preview.Destination); err != nil {
				return Screen{}, definitionAt(route.Path, "images", fmt.Errorf("nativeui: invalid image destination: %w", err))
			}
		}
	}
	for _, attachment := range screen.Attachments {
		if _, err := app.Resolve(attachment.Destination); err != nil {
			return Screen{}, definitionAt(route.Path, "attachments", fmt.Errorf("nativeui: invalid attachment destination: %w", err))
		}
	}
	if screen.FilePreview != nil {
		if _, err := app.Resolve(screen.FilePreview.File.Destination); err != nil {
			return Screen{}, definitionAt(route.Path, "file-preview", fmt.Errorf("nativeui: invalid file preview destination: %w", err))
		}
	}
	if err := componentValues(&screen); err != nil {
		return Screen{}, err
	}
	if _, _, err := app.resolve(destination, screen.Values); err != nil {
		return Screen{}, err
	}
	return screen, nil
}

func (app *App) resolve(destination string, values map[string]string) (Route, Request, error) {
	parsed, err := url.ParseRequestURI(destination)
	if err != nil || len(destination) > 4096 || parsed.IsAbs() || parsed.Host != "" || !validRoute(parsed.Path) || strings.Contains(destination, "#") {
		return Route{}, Request{}, ErrInvalidRoute
	}
	merged := make(map[string]string)
	query, err := url.ParseQuery(parsed.RawQuery)
	if err != nil {
		return Route{}, Request{}, ErrInvalidRoute
	}
	for key, items := range query {
		merged[key] = items[len(items)-1]
	}
	for key, value := range values {
		merged[key] = value
	}
	size := 0
	for key, value := range merged {
		if !behavior.SafeToken(key) {
			return Route{}, Request{}, ErrInvalidValues
		}
		size += len(key) + len(value)
	}
	if len(merged) > 128 || size > 8<<20 {
		return Route{}, Request{}, ErrInvalidValues
	}
	for _, route := range app.routes {
		params, matches := match(route.Path, parsed.Path)
		if matches {
			return route, Request{Route: destination, Params: params, Values: merged}, nil
		}
	}
	return Route{}, Request{}, ErrScreenNotFound
}

func validRoute(route string) bool {
	if !strings.HasPrefix(route, "/") || strings.ContainsAny(route, "?#\\") || strings.Contains(route, "//") || strings.IndexFunc(route, unicode.IsControl) >= 0 {
		return false
	}
	for _, segment := range strings.Split(route, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

func match(pattern, destination string) (map[string]string, bool) {
	expected, actual := strings.Split(pattern, "/"), strings.Split(destination, "/")
	if len(expected) != len(actual) {
		return nil, false
	}
	params := make(map[string]string)
	for index, segment := range expected {
		if strings.HasPrefix(segment, "{") && strings.HasSuffix(segment, "}") && len(segment) > 2 {
			if actual[index] == "" {
				return nil, false
			}
			params[segment[1:len(segment)-1]] = actual[index]
		} else if segment != actual[index] {
			return nil, false
		}
	}
	return params, true
}

func decodeValues(payload string) (map[string]string, error) {
	if payload == "" {
		return nil, nil
	}
	if len(payload) > 8<<20 || !strings.HasPrefix(strings.TrimSpace(payload), "{") {
		return nil, ErrInvalidValues
	}
	var values map[string]string
	if err := json.Unmarshal([]byte(payload), &values); err != nil || len(values) > 128 {
		return nil, ErrInvalidValues
	}
	return values, nil
}

func validateScreen(screen Screen, actions map[string]Handle) error {
	if (screen.List != nil || screen.Table != nil) && len(screen.Attachments) != 0 {
		return definitionPart("attachments", errors.New("nativeui: file attachments require form or text content"))
	}
	if err := validateAttachments(screen.Attachments); err != nil {
		return definitionPart("attachments", err)
	}
	if (screen.List != nil || screen.Table != nil) && len(screen.Images) != 0 {
		return definitionPart("images", errors.New("nativeui: image previews require form or text content"))
	}
	if err := validateImages(screen.Images); err != nil {
		return definitionPart("images", err)
	}
	content := 0
	if screen.List != nil {
		content++
		if err := validateList(*screen.List, actions); err != nil {
			return definitionPart("list", err)
		}
		if screen.List.ReorderAction != "" {
			for _, key := range []string{"row", "moveBefore", "moveAfter"} {
				if _, exists := screen.Values[key]; exists {
					return definitionPart("list", errors.New("nativeui: reserved list reorder value"))
				}
			}
		}
	}
	if screen.Table != nil {
		content++
		if err := validateTable(*screen.Table); err != nil {
			return definitionPart("table", err)
		}
	}
	if screen.Form != nil {
		content++
		if screen.Form.Style != "" && screen.Form.Style != "document" {
			return definitionPart("form", errors.New("nativeui: unsupported form style"))
		}
		keys := make(map[string]bool)
		if err := validateFields(screen.Form.Fields, keys, true); err != nil {
			return definitionPart("form", err)
		}
		if len(keys) == 0 {
			return definitionPart("form", errors.New("nativeui: empty form"))
		}
	}
	if screen.Text != "" {
		content++
	}
	if screen.RichText != nil {
		content++
		if err := screen.RichText.validate(); err != nil {
			return definitionPart("rich-text", err)
		}
	}
	if screen.Theme != nil {
		if err := validateScreenTheme(*screen.Theme); err != nil {
			return definitionPart("theme", err)
		}
	}
	viewNodeCount := 0
	var compIDs map[string]bool
	if screen.View != nil || (screen.Composer != nil && screen.Composer.Header != nil) {
		compIDs = make(map[string]bool, len(screen.Components))
		for _, comp := range screen.Components {
			compIDs[comp.ID] = true
		}
	}
	if screen.View != nil {
		content++
		if err := validateViewTreeWithCount(*screen.View, actions, compIDs, &viewNodeCount); err != nil {
			return definitionPart("view", err)
		}
	}
	if screen.FilePreview != nil {
		content++
		if err := validateFilePreview(*screen.FilePreview); err != nil {
			return definitionPart("file-preview", err)
		}
	}
	if progress := screen.Progress; progress != nil {
		if strings.TrimSpace(progress.Label) == "" || !uitext.Plain(progress.Label, 256) || progress.Max <= 0 || progress.Value < 0 || progress.Value > progress.Max {
			return definitionPart("progress", errors.New("nativeui: progress needs a plain label and a value between zero and a positive maximum"))
		}
	}
	if screen.Video != nil {
		if err := validateVideo(*screen.Video); err != nil {
			return definitionPart("video", err)
		}
	}
	if content == 0 && (len(screen.Components) != 0 || screen.Progress != nil || screen.Video != nil) {
		content++
	}
	if content != 1 || screen.Title == "" {
		return errors.New("nativeui: screen requires a title and one content kind")
	}
	seen := make(map[string]bool)
	var shortcuts map[string]string
	for _, action := range screen.Actions {
		if !behavior.SafeToken(action.ID) || action.Label == "" || seen[action.ID] {
			return definitionPart("actions", errors.New("nativeui: undeclared or duplicate screen action"))
		}
		if action.WindowRoute != "" {
			if actions[action.ID] != nil || action.Commit || action.ID == screen.FileDropAction {
				return definitionPart("actions", errors.New("nativeui: a window action cannot run a handler, commit or accept file drops"))
			}
		} else if actions[action.ID] == nil {
			return definitionPart("actions", errors.New("nativeui: undeclared or duplicate screen action"))
		}
		if screen.List != nil && action.ID == screen.List.ReorderAction {
			return definitionPart("actions", errors.New("nativeui: list reorder action cannot be a screen action"))
		}
		if action.Icon != "" && knownIcon(action.Icon) == "" {
			return definitionPart("actions", errors.New("nativeui: unsupported action icon"))
		}
		if action.ID == screen.FileDropAction && action.Commit {
			return definitionPart("file-drop", errors.New("nativeui: file drop action cannot commit"))
		}
		if action.Shortcut != "" {
			if err := validateShortcut(action.Shortcut); err != nil {
				return definitionPart("actions", fmt.Errorf("nativeui: action %q: %w", action.ID, err))
			}
			if id, exists := shortcuts[action.Shortcut]; exists {
				return definitionPart("actions", fmt.Errorf("nativeui: actions %q and %q both use shortcut %q", id, action.ID, action.Shortcut))
			}
			if shortcuts == nil {
				shortcuts = make(map[string]string)
			}
			shortcuts[action.Shortcut] = action.ID
		}
		seen[action.ID] = true
	}
	if screen.FileDropAction != "" && !seen[screen.FileDropAction] {
		return definitionPart("file-drop", errors.New("nativeui: file drop requires a declared screen action"))
	}
	if err := validateAppMenu(screen.AppMenu, seen); err != nil {
		return definitionPart("app-menu", err)
	}
	if err := validateNotificationAreaMenu(screen.NotificationAreaMenu, seen); err != nil {
		return definitionPart("notification-area-menu", err)
	}
	if err := validateScrollTo(screen.ScrollTo); err != nil {
		return definitionPart("scroll-to", err)
	}
	if err := validateLoadEarlier(screen, actions); err != nil {
		return definitionPart("load-earlier", err)
	}
	if composer := screen.Composer; composer != nil {
		if !behavior.SafeToken(composer.Action) || actions[composer.Action] == nil {
			return definitionPart("composer", errors.New("nativeui: composer requires a declared route action"))
		}
		if !behavior.SafeToken(composer.ValueKey) || composer.ValueKey == "row" || composer.ValueKey == "_csrf" || composer.ValueKey == "_gfw_selection" || composer.ValueKey == ComposerEditValueKey {
			return definitionPart("composer", errors.New("nativeui: invalid composer value key"))
		}
		if strings.TrimSpace(composer.SendLabel) == "" || !uitext.Plain(composer.SendLabel, 64) {
			return definitionPart("composer", errors.New("nativeui: invalid composer send label"))
		}
		if composer.Placeholder != "" && !uitext.Plain(composer.Placeholder, 256) {
			return definitionPart("composer", errors.New("nativeui: invalid composer placeholder"))
		}
		if composer.MaxLength < 0 || composer.MaxLength > MaxComposerLength {
			return definitionPart("composer", fmt.Errorf("nativeui: composer maxLength must be 0..%d", MaxComposerLength))
		}
		if screen.List != nil && composer.Action == screen.List.ReorderAction {
			return definitionPart("composer", errors.New("nativeui: composer action cannot be the list reorder action"))
		}
		if screen.FileDropAction != "" && composer.Action == screen.FileDropAction {
			return definitionPart("composer", errors.New("nativeui: composer action cannot be the file drop action"))
		}
		if len(composer.LeadingActions) > MaxComposerActions {
			return definitionPart("composer", fmt.Errorf("nativeui: composer leadingActions allows at most %d actions", MaxComposerActions))
		}
		if len(composer.TrailingActions) > MaxComposerActions {
			return definitionPart("composer", fmt.Errorf("nativeui: composer trailingActions allows at most %d actions", MaxComposerActions))
		}
		if err := validateComposerTriggers(screen, composer, actions); err != nil {
			return definitionPart("composer", err)
		}
		if err := validateComposerEdit(composer); err != nil {
			return definitionPart("composer", err)
		}
		triggerPrefixes := make(map[string]bool, len(composer.Triggers))
		for _, trig := range composer.Triggers {
			triggerPrefixes[trig.Prefix] = true
		}
		composerActionIDs := map[string]bool{composer.Action: true}
		for _, list := range [][]ComposerAction{composer.LeadingActions, composer.TrailingActions} {
			for _, act := range list {
				if !behavior.SafeToken(act.ID) {
					return definitionPart("composer", fmt.Errorf("nativeui: invalid composer action id %q", act.ID))
				}
				if composerActionIDs[act.ID] {
					return definitionPart("composer", fmt.Errorf("nativeui: duplicate composer action %q", act.ID))
				}
				if strings.TrimSpace(act.Label) == "" || !uitext.Plain(act.Label, 64) {
					return definitionPart("composer", fmt.Errorf("nativeui: invalid composer action label for %q", act.ID))
				}
				if act.Icon != "" && knownIcon(act.Icon) == "" {
					return definitionPart("composer", fmt.Errorf("nativeui: unsupported icon %q on composer action %q", act.Icon, act.ID))
				}
				modeCount := 0
				if act.Dictate != nil {
					modeCount++
				}
				if act.ActivateTrigger != "" {
					modeCount++
				}
				if len(act.Menu) > 0 {
					modeCount++
				}
				if modeCount > 1 {
					return definitionPart("composer", fmt.Errorf("nativeui: composer action %q may set at most one of dictate, activateTrigger, or menu", act.ID))
				}
				switch {
				case act.Dictate != nil:
					policy := act.Dictate.Policy
					if policy == "" {
						policy = speech.PreferOnDevice
					}
					if err := (speech.Request{
						Operation: speech.Recognize,
						Policy:    policy,
						Language:  act.Dictate.Language,
					}).Validate(); err != nil {
						return definitionPart("composer", fmt.Errorf("nativeui: invalid composer dictation on %q: %w", act.ID, err))
					}
				case act.ActivateTrigger != "":
					if !triggerPrefixes[act.ActivateTrigger] {
						return definitionPart("composer", fmt.Errorf("nativeui: composer action %q references unknown trigger %q", act.ID, act.ActivateTrigger))
					}
				case len(act.Menu) > 0:
					if len(act.Menu) > MaxComposerMenuItems {
						return definitionPart("composer", fmt.Errorf("nativeui: composer action %q menu allows at most %d items", act.ID, MaxComposerMenuItems))
					}
					seenMenu := make(map[string]bool, len(act.Menu))
					for _, item := range act.Menu {
						if !behavior.SafeToken(item.ID) || seenMenu[item.ID] {
							return definitionPart("composer", fmt.Errorf("nativeui: invalid or duplicate composer menu item id %q on %q", item.ID, act.ID))
						}
						seenMenu[item.ID] = true
						if strings.TrimSpace(item.Label) == "" || !uitext.Plain(item.Label, 64) {
							return definitionPart("composer", fmt.Errorf("nativeui: invalid composer menu item label for %q", item.ID))
						}
						if item.Icon != "" && knownIcon(item.Icon) == "" {
							return definitionPart("composer", fmt.Errorf("nativeui: unsupported icon %q on composer menu item %q", item.Icon, item.ID))
						}
						hasAction := item.Action != ""
						hasTrigger := item.ActivateTrigger != ""
						if hasAction == hasTrigger {
							return definitionPart("composer", fmt.Errorf("nativeui: composer menu item %q must set either action or activateTrigger", item.ID))
						}
						if hasAction {
							if err := validateComposerTriggerAction("menu item action", item.Action, screen, composer, actions); err != nil {
								return definitionPart("composer", err)
							}
							if len(item.Values) > 0 {
								if err := validateActionValues(item.Values); err != nil {
									return definitionPart("composer", fmt.Errorf("nativeui: invalid composer menu item values for %q: %w", item.ID, err))
								}
								for k, v := range item.Values {
									if k == "row" || k == "_csrf" || k == "_gfw_selection" || !utf8.ValidString(v) {
										return definitionPart("composer", fmt.Errorf("nativeui: invalid composer menu item value %q for %q", k, item.ID))
									}
								}
							}
						} else {
							if !triggerPrefixes[item.ActivateTrigger] {
								return definitionPart("composer", fmt.Errorf("nativeui: composer menu item %q references unknown trigger %q", item.ID, item.ActivateTrigger))
							}
							if len(item.Values) > 0 {
								return definitionPart("composer", fmt.Errorf("nativeui: composer menu item %q with activateTrigger cannot set values", item.ID))
							}
						}
					}
				default:
					if actions[act.ID] == nil {
						return definitionPart("composer", fmt.Errorf("nativeui: composer action %q requires a declared route action", act.ID))
					}
					if screen.List != nil && act.ID == screen.List.ReorderAction {
						return definitionPart("composer", fmt.Errorf("nativeui: composer action %q cannot be the list reorder action", act.ID))
					}
					if screen.FileDropAction != "" && act.ID == screen.FileDropAction {
						return definitionPart("composer", fmt.Errorf("nativeui: composer action %q cannot be the file drop action", act.ID))
					}
				}
				composerActionIDs[act.ID] = true
			}
		}
		if composer.Header != nil {
			if err := validateViewTreeWithCount(*composer.Header, actions, compIDs, &viewNodeCount); err != nil {
				return definitionPart("composer", fmt.Errorf("nativeui: invalid composer header: %w", err))
			}
			if viewReferencesAction(*composer.Header, composer.Action) {
				return definitionPart("composer", errors.New("nativeui: composer header action cannot be the composer send action"))
			}
			if screen.List != nil && screen.List.ReorderAction != "" && viewReferencesAction(*composer.Header, screen.List.ReorderAction) {
				return definitionPart("composer", errors.New("nativeui: composer header action cannot be the list reorder action"))
			}
			if screen.FileDropAction != "" && viewReferencesAction(*composer.Header, screen.FileDropAction) {
				return definitionPart("composer", errors.New("nativeui: composer header action cannot be the file drop action"))
			}
		}
	}
	return nil
}

func validateComposerEdit(composer *Composer) error {
	edit := composer.Edit
	if edit == nil {
		return nil
	}
	if strings.TrimSpace(edit.ID) == "" || !uitext.Plain(edit.ID, 128) {
		return errors.New("nativeui: composer edit requires a plain id of at most 128 bytes")
	}
	if len(edit.Content) > MaxComposerEditParts {
		return fmt.Errorf("nativeui: composer edit allows at most %d parts", MaxComposerEditParts)
	}
	for _, part := range edit.Content {
		if part.Text == "" || !uitext.Multiline(part.Text, 4*MaxComposerLength) {
			return errors.New("nativeui: invalid composer edit text")
		}
		if part.TokenLabel != "" && (strings.TrimSpace(part.TokenLabel) == "" || !uitext.Plain(part.TokenLabel, 96)) {
			return errors.New("nativeui: invalid composer edit tokenLabel")
		}
		if part.Tint != "" && !validHexColorRGB(part.Tint) {
			return fmt.Errorf("nativeui: invalid composer edit tint %q", part.Tint)
		}
	}
	if utf8.RuneCountInString(edit.Text()) > composer.MaxLength {
		return fmt.Errorf("nativeui: composer edit exceeds maxLength %d", composer.MaxLength)
	}
	return nil
}

func cloneComposerActions(in []ComposerAction) []ComposerAction {
	if len(in) == 0 {
		return nil
	}
	out := make([]ComposerAction, len(in))
	for i, act := range in {
		if act.Dictate != nil {
			d := *act.Dictate
			if d.Policy == "" {
				d.Policy = speech.PreferOnDevice
			}
			act.Dictate = &d
		}
		if len(act.Menu) > 0 {
			menu := make([]ComposerMenuItem, len(act.Menu))
			for j, item := range act.Menu {
				item.Values = maps.Clone(item.Values)
				menu[j] = item
			}
			act.Menu = menu
		}
		out[i] = act
	}
	return out
}

func validComposerTriggerPrefix(prefix string) bool {
	if len(prefix) < 1 || len(prefix) > 2 {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		if prefix[i] < 0x21 || prefix[i] > 0x7e {
			return false
		}
	}
	return true
}

func validateComposerTriggerAction(kind, action string, screen Screen, composer *Composer, actions map[string]Handle) error {
	if !behavior.SafeToken(action) || actions[action] == nil {
		return fmt.Errorf("nativeui: composer trigger %s %q requires a declared route action", kind, action)
	}
	if action == composer.Action {
		return fmt.Errorf("nativeui: composer trigger %s %q cannot be the composer send action", kind, action)
	}
	if screen.List != nil && action == screen.List.ReorderAction {
		return fmt.Errorf("nativeui: composer trigger %s %q cannot be the list reorder action", kind, action)
	}
	if screen.FileDropAction != "" && action == screen.FileDropAction {
		return fmt.Errorf("nativeui: composer trigger %s %q cannot be the file drop action", kind, action)
	}
	return nil
}

func validateComposerTriggers(screen Screen, composer *Composer, actions map[string]Handle) error {
	if len(composer.Triggers) > MaxComposerTriggers {
		return fmt.Errorf("nativeui: composer triggers allows at most %d triggers", MaxComposerTriggers)
	}
	seenPrefixes := make(map[string]bool, len(composer.Triggers))
	totalItems := 0
	for _, trig := range composer.Triggers {
		if !validComposerTriggerPrefix(trig.Prefix) {
			return fmt.Errorf("nativeui: invalid composer trigger prefix %q", trig.Prefix)
		}
		if seenPrefixes[trig.Prefix] {
			return fmt.Errorf("nativeui: duplicate composer trigger prefix %q", trig.Prefix)
		}
		seenPrefixes[trig.Prefix] = true
		if trig.Label != "" && !uitext.Plain(trig.Label, 64) {
			return fmt.Errorf("nativeui: invalid composer trigger label for %q", trig.Prefix)
		}
		switch trig.Presentation {
		case "", "popover", "sheet", "action":
		default:
			return fmt.Errorf("nativeui: unsupported composer trigger presentation %q for %q", trig.Presentation, trig.Prefix)
		}
		if trig.Presentation == "action" && trig.Action == "" {
			return fmt.Errorf("nativeui: composer trigger %q with action presentation requires action", trig.Prefix)
		}
		if trig.Action != "" {
			if err := validateComposerTriggerAction("action", trig.Action, screen, composer, actions); err != nil {
				return err
			}
		}
		if trig.QueryAction != "" {
			if err := validateComposerTriggerAction("queryAction", trig.QueryAction, screen, composer, actions); err != nil {
				return err
			}
		}
		if len(trig.Items) > MaxComposerTriggerItems {
			return fmt.Errorf("nativeui: composer trigger %q allows at most %d items", trig.Prefix, MaxComposerTriggerItems)
		}
		totalItems += len(trig.Items)
		if totalItems > MaxComposerTotalTriggerItems {
			return fmt.Errorf("nativeui: composer triggers allow at most %d total items", MaxComposerTotalTriggerItems)
		}
		seenItems := make(map[string]bool, len(trig.Items))
		for _, item := range trig.Items {
			if !behavior.SafeToken(item.ID) || seenItems[item.ID] {
				return fmt.Errorf("nativeui: invalid or duplicate composer trigger item id %q on %q", item.ID, trig.Prefix)
			}
			seenItems[item.ID] = true
			if strings.TrimSpace(item.Label) == "" || !uitext.Plain(item.Label, 128) {
				return fmt.Errorf("nativeui: invalid composer trigger item label for %q", item.ID)
			}
			if item.Subtitle != "" && !uitext.Plain(item.Subtitle, 160) {
				return fmt.Errorf("nativeui: invalid composer trigger item subtitle for %q", item.ID)
			}
			if item.Badge != "" && !uitext.Plain(item.Badge, 32) {
				return fmt.Errorf("nativeui: invalid composer trigger item badge for %q", item.ID)
			}
			if item.Icon != "" && knownIcon(item.Icon) == "" {
				return fmt.Errorf("nativeui: unsupported icon %q on composer trigger item %q", item.Icon, item.ID)
			}
			if item.Tint != "" && !validHexColorRGB(item.Tint) {
				return fmt.Errorf("nativeui: invalid tint %q on composer trigger item %q", item.Tint, item.ID)
			}
			if item.Keywords != "" && !uitext.Plain(item.Keywords, 160) {
				return fmt.Errorf("nativeui: invalid composer trigger item keywords for %q", item.ID)
			}
			if item.InsertText != "" && !uitext.Multiline(item.InsertText, 512) {
				return fmt.Errorf("nativeui: invalid composer trigger item insertText for %q", item.ID)
			}
			if item.TokenLabel != "" && (strings.TrimSpace(item.TokenLabel) == "" || !uitext.Plain(item.TokenLabel, 96)) {
				return fmt.Errorf("nativeui: invalid composer trigger item tokenLabel for %q", item.ID)
			}
			if item.Action != "" {
				if err := validateComposerTriggerAction("item action", item.Action, screen, composer, actions); err != nil {
					return err
				}
			}
			if len(item.Values) > 0 {
				if err := validateActionValues(item.Values); err != nil {
					return fmt.Errorf("nativeui: invalid composer trigger item values for %q: %w", item.ID, err)
				}
				for k, v := range item.Values {
					if k == "row" || k == "_csrf" || k == "_gfw_selection" || !utf8.ValidString(v) {
						return fmt.Errorf("nativeui: invalid composer trigger item value %q for %q", k, item.ID)
					}
				}
			}
		}
	}
	return nil
}

func encode(response Response) (string, error) {
	encoded, err := json.Marshal(response)
	return string(encoded), err
}

// replaceable lists the core capabilities a compiled library may serve in
// place of a renderer, and the extension kind that may do so.
var replaceable = map[Capability]extension.Kind{
	CapabilityPhotos:  extension.FileKind,
	CapabilityCamera:  extension.FileKind,
	CapabilityScanner: extension.ServiceKind,
}

// IsCoreCapability reports whether capability belongs to the core protocol
// rather than to a compiled extension.
func IsCoreCapability(capability string) bool { return knownCapability(Capability(capability)) }

// CheckCoreCapabilities rejects a manifest that claims a core capability
// without listing it in "replaces", or that replaces one its kind cannot serve.
func CheckCoreCapabilities(manifest extension.Manifest) error {
	for _, replaced := range manifest.Replaces {
		if !knownCapability(Capability(replaced)) {
			return fmt.Errorf("nativeui: extension %s lists %q in replaces, which is not a core capability; replaces is only for core capabilities such as scanner/v1", manifest.Name, replaced)
		}
	}
	for _, capability := range manifest.Capabilities {
		if !knownCapability(Capability(capability)) {
			continue
		}
		kind, allowed := replaceable[Capability(capability)]
		if !allowed || kind != manifest.EffectiveKind() {
			return fmt.Errorf("nativeui: extension %s cannot serve core capability %q; choose a namespaced capability such as %s", manifest.Name, capability, manifest.Name)
		}
		if !slices.Contains(manifest.Replaces, capability) {
			return fmt.Errorf("nativeui: extension %s claims core capability %q; add it to \"replaces\" in %s if the library intentionally serves it", manifest.Name, capability, extension.ManifestName)
		}
	}
	return nil
}
