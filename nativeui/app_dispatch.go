package nativeui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/internal/actionorigin"
	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

type actionRequestKey struct{}
type actionRenderKey struct{}
type requireComposerDraftKey struct{}

func withActionRender(ctx context.Context) context.Context {
	return context.WithValue(ctx, actionRenderKey{}, true)
}

func forActionFrom(ctx context.Context) bool {
	ok, _ := ctx.Value(actionRenderKey{}).(bool)
	return ok
}

// WithRequiredComposerDraftKey marks a stateless Dispatch context so Go
// refuses submissions for a keyed composer unless ComposerDraftValueKey matches.
func WithRequiredComposerDraftKey(ctx context.Context) context.Context {
	return context.WithValue(ctx, requireComposerDraftKey{}, true)
}

// A render or a continuation must never inherit permission to open media.
func invokeAction(ctx context.Context, handle Handle, request Request) (Result, error) {
	id, _ := ctx.Value(actionRequestKey{}).(string)
	defer actionorigin.Begin(id)()
	return handle(ctx, request)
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
	result, err := invokeAction(ctx, handle, request)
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
	if err := checkNonCommittingSurfaces(screen, action, request.Values, result.Service); err != nil {
		return Response{}, err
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
	if previous != nil {
		return app.commandResult(ctx, route, result, previous.Form, true)
	}
	// Direct dispatch has no subsequent open, even inside a command handler.
	return app.result(ctx, route, result, screen.Form, true, false)
}

func (app *App) actionRequest(ctx context.Context, destination, action string, values map[string]string, previous *Screen, submitSecure bool) (Screen, Request, error) {
	requireDraftKey, _ := ctx.Value(requireComposerDraftKey{}).(bool)
	_, request, err := app.resolve(destination, values)
	if err != nil {
		return Screen{}, Request{}, err
	}
	expectedDraftKey, hasDraftKey := request.Values[ComposerDraftValueKey]
	delete(request.Values, ComposerDraftValueKey)
	var query map[string]string
	if previous != nil {
		query = authorizedQuery(*previous)
	}
	screen, err := app.Render(withActionRender(ctx), destination, query)
	if err != nil {
		return Screen{}, Request{}, err
	}
	if previous != nil && previous.composerDraftKey() != screen.composerDraftKey() {
		return Screen{}, Request{}, changedComposer()
	}
	if previous == nil {
		currentDraftKey := screen.composerDraftKey()
		if (hasDraftKey && expectedDraftKey != currentDraftKey) || (requireDraftKey && currentDraftKey != "" && !hasDraftKey) {
			return Screen{}, Request{}, changedComposer()
		}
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
	request.Instance = instanceFrom(ctx)
	request.ComposerDraftKey = screen.composerDraftKey()
	return screen, request, err
}

func unavailableAction(action string) *ActionError {
	return &ActionError{Code: "forbidden", Message: "This action is no longer available.", Fields: map[string]string{"action": "Choose an action on the current screen."}, Err: fmt.Errorf("%w %q", ErrUnknownAction, action)}
}

func (app *App) commandResult(ctx context.Context, route Route, result Result, form *Form, explicitAction bool) (Response, error) {
	contract, _ := RendererContract(ctx)
	deferred := contract.OperationSupport(CapabilityNavigation, "deferred-open") == SupportAvailable
	return app.result(ctx, route, result, form, explicitAction, deferred)
}

func (app *App) result(ctx context.Context, route Route, result Result, form *Form, explicitAction, deferred bool) (Response, error) {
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
		requiresExplicit := !explicitAction || result.Saved != nil || result.ClearDraft
		if result.Service.Print != nil && requiresExplicit {
			return Response{}, errors.New("nativeui: printing requires an explicit action that preserves the screen and editor")
		}
		if result.Service.Share != nil && len(result.Service.Share.StreamFiles) != 0 && requiresExplicit {
			return Response{}, errors.New("nativeui: streamed file sharing requires an explicit action that preserves the screen and editor")
		}
		if result.Service.SavePhoto != nil && (result.Saved != nil || result.ClearDraft) {
			return Response{}, errors.New("nativeui: photo save requires an action that preserves the screen and editor")
		}
		if result.Service.StatusBar != nil && requiresExplicit {
			return Response{}, errors.New("nativeui: status-bar appearance requires an explicit action that preserves the editor")
		}
		if result.Service.StoreReview != nil && requiresExplicit {
			return Response{}, errors.New("nativeui: store review requires an explicit action that preserves the screen and editor")
		}
		if result.Service.AudioRoute != nil && requiresExplicit {
			return Response{}, errors.New("nativeui: audio route selection requires an explicit action that preserves the screen and editor")
		}
		if result.Service.Orientation != nil && requiresExplicit {
			return Response{}, errors.New("nativeui: orientation requires an explicit action that preserves the screen and editor")
		}
		if result.Service.MediaControls != nil && requiresExplicit {
			return Response{}, errors.New("nativeui: media controls require an explicit action that preserves the screen and editor")
		}
		if result.Service.BluetoothLE != nil && requiresExplicit {
			return Response{}, errors.New("nativeui: Bluetooth LE requires an explicit action that preserves the screen and editor")
		}
		if err := app.validateSurfaceService(result); err != nil {
			return Response{}, err
		}
		if result.Service.NFC != nil && requiresExplicit {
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
		snapshot, err := snapshotService(result.Service)
		if err != nil {
			return Response{}, err
		}
		response.Service = snapshot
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
		screen, err := app.resolveNavigation(ctx, result, deferred)
		if err != nil {
			return Response{}, err
		}
		response.Screen = screen
	}
	return response, nil
}

func (app *App) resolveNavigation(ctx context.Context, result Result, deferred bool) (*Screen, error) {
	nav := result.Navigation
	switch nav.Kind {
	case "push", "sheet", "replace":
		return app.navigationScreen(ctx, nav.Route, deferred)
	case "pop", "dismiss":
		if nav.Route != "" {
			_, err := app.Resolve(nav.Route)
			return nil, err
		}
	case "reset-tabs":
		if nav.Route != "" || result.Share != "" || result.ComposerInsert != nil {
			return nil, errors.New("nativeui: reset-tabs reopens the app root without a route, share or composer insertion")
		}
		contract, _ := RendererContract(ctx)
		if contract.OperationSupport(CapabilityNavigation, nav.Kind) != SupportAvailable {
			return nil, &ActionError{Code: "unsupported", Message: "This renderer cannot reset tabs."}
		}
	default:
		return nil, errors.New("nativeui: unsupported navigation")
	}
	return nil, nil
}

func (app *App) navigationScreen(ctx context.Context, route string, deferred bool) (*Screen, error) {
	if deferred {
		_, err := app.Resolve(route)
		return nil, err
	}
	screen, err := app.Render(withInstance(ctx, ""), route, nil)
	return &screen, err
}

func snapshotService(service *ServiceRequest) (*ServiceRequest, error) {
	snapshot := cloneService(service)
	if snapshot == nil {
		return nil, errors.New("nativeui: invalid service request encoding")
	}
	if source := service.OCR; source != nil {
		// Keep the snapshot with the action until the runtime admits it.
		snapshot.OCR.Image = source.Image
		snapshot.OCR.Image.Data = slices.Clone(source.Image.Data)
	}
	if source := service.Share; source != nil && len(source.StreamFiles) != 0 {
		// Keep the validated snapshot handles with the action until the runtime admits or refuses it.
		snapshot.Share.StreamFiles = slices.Clone(source.StreamFiles)
	}
	return snapshot, nil
}

func checkNonCommittingSurfaces(screen Screen, action string, values map[string]string, service *ServiceRequest) error {
	if service == nil {
		return nil
	}
	if hasWidgetActions(service) {
		if def, err := availableAction(screen, action, values); err != nil || def.Commit {
			return errors.New("nativeui: widget actions require a non-committing action")
		}
	}
	if service.QuickActions != nil {
		if def, err := availableAction(screen, action, values); err != nil || def.Commit {
			return errors.New("nativeui: quick actions require a non-committing action")
		}
	}
	if service.Spotlight != nil {
		if def, err := availableAction(screen, action, values); err != nil || def.Commit {
			return errors.New("nativeui: spotlight indexing requires a non-committing action")
		}
	}
	return nil
}

func (app *App) validateSurfaceService(result Result) error {
	preservesEditor := result.Saved == nil && !result.ClearDraft
	if hasWidgetActions(result.Service) && !preservesEditor {
		return errors.New("nativeui: widget actions require an action that preserves the editor")
	}
	if w := result.Service.Widget; w != nil && w.Snapshot != nil {
		if _, err := app.Resolve(w.Snapshot.Route); err != nil {
			return err
		}
		for _, a := range w.Snapshot.Actions {
			if _, err := app.Resolve(a.Route); err != nil {
				return err
			}
		}
	}
	if qa := result.Service.QuickActions; qa != nil {
		if !preservesEditor {
			return errors.New("nativeui: quick actions require an action that preserves the editor")
		}
		if err := app.resolveRoutes(len(qa.Items), func(i int) string { return qa.Items[i].Route }); err != nil {
			return err
		}
	}
	if sp := result.Service.Spotlight; sp != nil {
		if !preservesEditor {
			return errors.New("nativeui: spotlight indexing requires an action that preserves the editor")
		}
		return app.resolveRoutes(len(sp.Items), func(i int) string { return sp.Items[i].Route })
	}
	return nil
}

func (app *App) resolveRoutes(n int, routeAt func(int) string) error {
	for i := range n {
		if _, err := app.Resolve(routeAt(i)); err != nil {
			return err
		}
	}
	return nil
}
