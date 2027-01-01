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
