package nativeui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"github.com/DonaldMurillo/gofastr-native/behavior"
)

// Only contain the application callback. A panic must not expose the request
// in a renderer error or leave a live read waiting for a reply.
func invokeScreen(render Render, ctx context.Context, req Request) (screen Screen, err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("nativeui: screen callback panicked")
		}
	}()
	return render(ctx, req)
}

// Render resolves and validates a screen without a JSON encode/decode boundary.
func (app *App) Render(ctx context.Context, destination string, values map[string]string) (Screen, error) {
	route, request, err := app.resolve(destination, values)
	if err != nil {
		return Screen{}, err
	}
	request.Viewport = viewportFrom(ctx)
	request.Instance = instanceFrom(ctx)
	request.ForAction = forActionFrom(ctx)
	request.Refresh = refreshFrom(ctx)
	screen, err := invokeScreen(route.Screen, ctx, request)
	if err != nil {
		return Screen{}, err
	}
	screen.Route, screen.Values = request.Route, request.Values
	if screen.Protection != nil {
		if screen.Protection.LockRoute == screen.Route {
			return Screen{}, definitionAt(route.Path, "protection", errors.New("nativeui: a protected screen needs a separate lock route"))
		}
		if err := app.validateDestination(screen.Protection.LockRoute); err != nil {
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
			header := cloneViewPtr(composer.Header)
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
		target, err := app.resolveRouteOnly(action.WindowRoute)
		if err != nil || target.Path != action.WindowRoute || strings.ContainsAny(target.Path, "{}") {
			return Screen{}, definitionAt(route.Path, "actions", fmt.Errorf("nativeui: action %q requires a registered literal window route", action.ID))
		}
	}
	contract, _ := RendererContract(ctx)
	if contract.Capabilities[CapabilitySecondaryWindows] != SupportAvailable {
		hideWindowActions(&screen)
	}
	if screen.Composer != nil {
		screen.Composer.ImagePaste = screen.Composer.imagePasteFor(contract)
		screen.Composer.PersistDraft = screen.Composer.supportsPersistence(contract)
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
			if err := app.validateDestination(row.Destination); err != nil {
				return Screen{}, definitionAt(route.Path, "row-destination", fmt.Errorf("nativeui: invalid row destination: %w", err))
			}
		}
	}
	if table := screen.Table; table != nil {
		for _, row := range table.Rows {
			if row.Destination != "" {
				if err := app.validateDestination(row.Destination); err != nil {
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
		if err := app.validateViewDestinations(screen.View); err != nil {
			return Screen{}, definitionAt(route.Path, "view", fmt.Errorf("nativeui: invalid view destination: %w", err))
		}
		screen.requireAvailable(CapabilityView)
	}
	if screen.Composer != nil && screen.Composer.Header != nil {
		if err := app.validateViewDestinations(screen.Composer.Header); err != nil {
			return Screen{}, definitionAt(route.Path, "composer", fmt.Errorf("nativeui: invalid composer header destination: %w", err))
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
			if err := app.validateDestination(preview.Destination); err != nil {
				return Screen{}, definitionAt(route.Path, "images", fmt.Errorf("nativeui: invalid image destination: %w", err))
			}
		}
	}
	for _, attachment := range screen.Attachments {
		if err := app.validateDestination(attachment.Destination); err != nil {
			return Screen{}, definitionAt(route.Path, "attachments", fmt.Errorf("nativeui: invalid attachment destination: %w", err))
		}
	}
	if screen.FilePreview != nil {
		if err := app.validateDestination(screen.FilePreview.File.Destination); err != nil {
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

func (app *App) indexRoute(index int, pattern string) {
	segments := strings.Split(pattern, "/")
	isParam := make([]bool, len(segments))
	paramKey := make([]string, len(segments))
	paramCount := 0
	for i, seg := range segments {
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") && len(seg) > 2 {
			isParam[i] = true
			paramKey[i] = seg[1 : len(seg)-1]
			paramCount++
		}
	}
	if paramCount == 0 {
		for _, cr := range app.paramRoutes {
			if _, ok := matchCompiled(cr, pattern, false); ok {
				return
			}
		}
		app.literalRoutes[pattern] = index
		return
	}
	app.paramRoutes = append(app.paramRoutes, compiledRoute{
		index:      index,
		segments:   segments,
		isParam:    isParam,
		paramKey:   paramKey,
		paramCount: paramCount,
	})
}

func (app *App) matchRoute(path string, wantParams bool) (int, map[string]string, bool) {
	if idx, ok := app.literalRoutes[path]; ok {
		if wantParams {
			return idx, make(map[string]string), true
		}
		return idx, nil, true
	}
	for i := range app.paramRoutes {
		if params, ok := matchCompiled(app.paramRoutes[i], path, wantParams); ok {
			return app.paramRoutes[i].index, params, true
		}
	}
	return -1, nil, false
}

func matchCompiled(cr compiledRoute, path string, wantParams bool) (map[string]string, bool) {
	if len(path) == 0 || path[0] != '/' {
		return nil, false
	}
	rest := path[1:]
	n := len(cr.segments)
	for i := 1; i < n; i++ {
		var seg string
		if i < n-1 {
			slash := strings.IndexByte(rest, '/')
			if slash < 0 {
				return nil, false
			}
			seg = rest[:slash]
			rest = rest[slash+1:]
		} else {
			if strings.IndexByte(rest, '/') >= 0 {
				return nil, false
			}
			seg = rest
		}
		if cr.isParam[i] {
			if seg == "" {
				return nil, false
			}
		} else if seg != cr.segments[i] {
			return nil, false
		}
	}
	if !wantParams {
		return nil, true
	}
	params := make(map[string]string, cr.paramCount)
	rest = path[1:]
	for i := 1; i < n; i++ {
		var seg string
		if i < n-1 {
			slash := strings.IndexByte(rest, '/')
			seg = rest[:slash]
			rest = rest[slash+1:]
		} else {
			seg = rest
		}
		if cr.isParam[i] {
			params[cr.paramKey[i]] = seg
		}
	}
	return params, true
}

func (app *App) hasDestination(destination string) bool {
	return app.validateDestination(destination) == nil
}

func (app *App) validateDestination(destination string) error {
	_, err := app.resolveRouteOnly(destination)
	return err
}

func (app *App) validateViewDestinations(node *View) error {
	if node.Destination != "" {
		if err := app.validateDestination(node.Destination); err != nil {
			return err
		}
	}
	for i := range node.Children {
		if err := app.validateViewDestinations(&node.Children[i]); err != nil {
			return err
		}
	}
	return nil
}

func (app *App) resolveRouteOnly(destination string) (Route, error) {
	if len(destination) == 0 || len(destination) > 4096 || destination[0] != '/' || strings.IndexByte(destination, '#') >= 0 {
		return Route{}, ErrInvalidRoute
	}
	if strings.IndexByte(destination, '?') < 0 && strings.IndexByte(destination, '%') < 0 {
		if !validRoute(destination) {
			return Route{}, ErrInvalidRoute
		}
		if idx, _, ok := app.matchRoute(destination, false); ok {
			return app.routes[idx], nil
		}
		return Route{}, ErrScreenNotFound
	}
	route, _, err := app.resolveWithParams(destination, nil, false)
	return route, err
}

func (app *App) resolve(destination string, values map[string]string) (Route, Request, error) {
	return app.resolveWithParams(destination, values, true)
}

func (app *App) resolveWithParams(destination string, values map[string]string, wantParams bool) (Route, Request, error) {
	parsed, err := url.ParseRequestURI(destination)
	if err != nil || len(destination) > 4096 || parsed.IsAbs() || parsed.Host != "" || !validRoute(parsed.Path) || strings.Contains(destination, "#") {
		return Route{}, Request{}, ErrInvalidRoute
	}
	merged := make(map[string]string, len(values))
	if parsed.RawQuery != "" {
		query, err := url.ParseQuery(parsed.RawQuery)
		if err != nil {
			return Route{}, Request{}, ErrInvalidRoute
		}
		for key, items := range query {
			merged[key] = items[len(items)-1]
		}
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
	if idx, params, ok := app.matchRoute(parsed.Path, wantParams); ok {
		return app.routes[idx], Request{Route: destination, Params: params, Values: merged}, nil
	}
	return Route{}, Request{}, ErrScreenNotFound
}

func validRoute(route string) bool {
	if !strings.HasPrefix(route, "/") || strings.ContainsAny(route, "?#\\") || strings.Contains(route, "//") || strings.IndexFunc(route, unicode.IsControl) >= 0 {
		return false
	}
	rest := route[1:]
	for {
		slash := strings.IndexByte(rest, '/')
		seg := rest
		if slash >= 0 {
			seg = rest[:slash]
		}
		if seg == "." || seg == ".." {
			return false
		}
		if slash < 0 {
			break
		}
		rest = rest[slash+1:]
	}
	return true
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
