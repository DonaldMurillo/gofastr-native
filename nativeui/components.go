package nativeui

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/video"
	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

func validateFields(fields []Field, keys map[string]bool, form bool) error {
	if len(fields) > 128 {
		return errors.New("nativeui: too many fields")
	}
	for _, field := range fields {
		if !behavior.SafeToken(field.Key) || field.Key == "row" || keys[field.Key] || strings.TrimSpace(field.Label) == "" || (field.Style != "" && field.Style != "body" && field.Style != "title" && field.Style != "detail") {
			return errors.New("nativeui: invalid or duplicate field")
		}
		keys[field.Key] = true
		if field.Kind != "select" && field.Kind != FieldCombobox && len(field.Options) != 0 {
			return errors.New("nativeui: only select and combobox fields accept options")
		}
		if field.Kind != "number" && field.Number != nil {
			return errors.New("nativeui: only number fields accept numeric bounds")
		}
		if field.ReadOnly && field.Kind != FieldSecureText {
			return errors.New("nativeui: only secure text fields accept read-only mode")
		}
		if field.Kind != "slider" && field.Slider != nil {
			return errors.New("nativeui: only slider fields accept a slider range")
		}
		switch field.Kind {
		case "text", "multiline", "toggle", "date", "time":
		case FieldSecureText:
			if !form || field.Value != "" {
				return errors.New("nativeui: secure text fields require a form and an empty initial value")
			}
		case "number":
			if !form || field.Number == nil {
				return errors.New("nativeui: number fields require a form and numeric bounds")
			}
			if err := field.Number.validate(); err != nil {
				return fmt.Errorf("nativeui: invalid field %q: %w", field.Key, err)
			}
		case "slider":
			if !form || field.Slider == nil {
				return errors.New("nativeui: sliders require a form and a slider range")
			}
			if field.Style == "title" {
				return errors.New("nativeui: a slider cannot be a document title")
			}
		case "select", FieldCombobox:
			maxOptions := 256
			if field.Kind == FieldCombobox {
				maxOptions = MaxComboboxOptions
				if !uitext.Plain(field.Label, 256) || (field.Placeholder != "" && !uitext.Plain(field.Placeholder, 256)) {
					return errors.New("nativeui: combobox label and placeholder must be bounded plain text")
				}
			}
			if len(field.Options) == 0 || len(field.Options) > maxOptions {
				return fmt.Errorf("nativeui: %s requires bounded options", field.Kind)
			}
			seen := make(map[string]bool, len(field.Options))
			for _, option := range field.Options {
				if option.Value != "" && !behavior.SafeToken(option.Value) || seen[option.Value] || strings.TrimSpace(option.Label) == "" ||
					(field.Kind == FieldCombobox && !uitext.Plain(option.Label, 256)) {
					return fmt.Errorf("nativeui: invalid or duplicate %s option", field.Kind)
				}
				seen[option.Value] = true
			}
		default:
			return errors.New("nativeui: unsupported field kind")
		}
		if field.Value != "" || field.Kind == "slider" {
			if message := fieldValueError(field, field.Value, false); message != "" {
				return fmt.Errorf("nativeui: invalid field %q: %s", field.Key, message)
			}
		}
	}
	return nil
}

func fieldValueError(field Field, value string, required bool) string {
	if field.Kind == "slider" {
		if _, err := field.Slider.Parse(value); err != nil {
			return err.Error()
		}
		return ""
	}
	if value == "" {
		if required && field.Required {
			if field.Kind == FieldCombobox {
				for _, option := range field.Options {
					if option.Value == "" && (!option.Disabled || field.Disabled && field.Value == "") {
						return ""
					}
				}
			}
			return "Required."
		}
		return ""
	}
	if required && field.Required && strings.TrimSpace(value) == "" {
		return "Required."
	}
	switch field.Kind {
	case FieldSecureText:
		if !utf8.ValidString(value) || strings.ContainsAny(value, "\x00\r\n") {
			return "Enter text on one line."
		}
	case "number":
		if _, _, err := field.Number.Parse(value); err != nil {
			return err.Error()
		}
	case "toggle":
		if value != "true" && value != "false" {
			return "Choose true or false."
		}
	case "select", FieldCombobox:
		for _, option := range field.Options {
			if option.Value == value && (!option.Disabled || field.Disabled && field.Value == value) {
				return ""
			}
		}
		return "Choose an available option."
	case "date", "time":
		layout, message := "2006-01-02", "Use a valid date in YYYY-MM-DD format."
		if field.Kind == "time" {
			layout, message = "15:04", "Use a valid time in HH:MM format."
		}
		parsed, err := time.Parse(layout, value)
		if err != nil || parsed.Format(layout) != value || field.Kind == "date" && parsed.Year() < 1 {
			return message
		}
	}
	return ""
}

func validateList(list List, actions map[string]Handle) error {
	if list.Grid != nil && (list.Grid.Columns < 1 || list.Grid.Columns > 6 || len(list.Rows) > 128) {
		return errors.New("nativeui: a grid needs 1 to 6 columns and at most 128 items")
	}
	if list.Grid != nil && (len(list.Sections) != 0 || list.ReorderAction != "") {
		return errors.New("nativeui: a grid cannot have sections or reordering")
	}
	if list.ReorderAction != "" {
		if !behavior.SafeToken(list.ReorderAction) || actions[list.ReorderAction] == nil {
			return errors.New("nativeui: invalid or undeclared list reorder action")
		}
		if list.Paging != nil || list.Selection != nil || list.SearchKey != "" || len(list.Filters) != 0 || len(list.Sections) != 0 {
			return errors.New("nativeui: reordering requires a list without paging, multi-selection, search, filters or sections")
		}
	}
	keys := make(map[string]bool)
	if list.SearchKey != "" {
		if !behavior.SafeToken(list.SearchKey) || list.SearchKey == "row" {
			return errors.New("nativeui: invalid search key")
		}
		keys[list.SearchKey] = true
	}
	if err := validateFields(list.Filters, keys, false); err != nil {
		return err
	}
	if len(list.Sections) != 0 && len(list.Rows) != 0 {
		return errors.New("nativeui: a list cannot have both rows and sections")
	}
	sections := make(map[string]bool)
	for _, section := range list.Sections {
		if !behavior.SafeToken(section.ID) || sections[section.ID] || strings.TrimSpace(section.Header) == "" || strings.ContainsAny(section.Header, "\x00\r\n") {
			return errors.New("nativeui: invalid or duplicate list section")
		}
		sections[section.ID] = true
	}
	available := make(map[string]bool)
	for _, row := range list.OrderedRows() {
		if list.Grid != nil && len(row.LeadingActions)+len(row.TrailingActions) > 0 {
			return errors.New("nativeui: grid rows do not support swipe actions")
		}
		rowActions := append(append([]RowAction(nil), row.LeadingActions...), row.TrailingActions...)
		if row.ID != "" || list.Grid != nil || list.ReorderAction != "" || len(list.Sections) != 0 || list.Selection != nil || len(rowActions) != 0 {
			if !behavior.SafeToken(row.ID) {
				return errors.New("nativeui: invalid row ID")
			}
			if _, exists := available[row.ID]; exists {
				return errors.New("nativeui: duplicate row ID")
			}
			available[row.ID] = !row.Disabled
		}
		if strings.TrimSpace(row.Title) == "" || len(rowActions) > 16 {
			return errors.New("nativeui: invalid row title or action count")
		}
		for _, text := range []struct {
			value   string
			matches []TextRange
		}{{row.Title, row.TitleMatches}, {row.Subtitle, row.SubtitleMatches}} {
			last := 0
			if len(text.matches) > 32 {
				return errors.New("nativeui: too many text matches")
			}
			for _, match := range text.matches {
				if match.Start < last || match.End <= match.Start || match.End > len([]rune(text.value)) {
					return errors.New("nativeui: invalid text match")
				}
				last = match.End
			}
		}
		if row.Icon != "" && row.Icon != IconFile && row.Icon != IconPhoto && row.Icon != IconAudio {
			return errors.New("nativeui: unsupported row icon")
		}
		seen := make(map[string]bool)
		for _, action := range rowActions {
			if !behavior.SafeToken(action.ID) || action.ID == list.ReorderAction || actions[action.ID] == nil || seen[action.ID] || strings.TrimSpace(action.Label) == "" || action.Role != "" && action.Role != "destructive" || action.Role == "destructive" && action.FullSwipe {
				return errors.New("nativeui: invalid, undeclared, or duplicate row action")
			}
			seen[action.ID] = true
		}
	}
	if list.Selection != nil {
		selection := list.Selection
		if err := validateCollectionSelection(selection, available, keys, selection.Maximum); err != nil {
			return err
		}
		keys[selection.Key] = true
	}
	if list.Paging != nil {
		paging := list.Paging
		if !behavior.SafeToken(paging.Key) || paging.Key == "row" || keys[paging.Key] || strings.TrimSpace(paging.Label) == "" {
			return errors.New("nativeui: invalid paging control")
		}
		if paging.Next != "" {
			if _, err := (behavior.CollectionState{}).LoadMore(paging.Next); err != nil {
				return fmt.Errorf("nativeui: invalid next page: %w", err)
			}
		}
	}
	return nil
}

func validateCollectionSelection(selection *Selection, available, keys map[string]bool, maximum int) error {
	if !behavior.SafeToken(selection.Key) || selection.Key == "row" || keys[selection.Key] || len(selection.Options) != 0 || selection.Multiple || selection.Min != 0 || selection.Max != 0 {
		return errors.New("nativeui: invalid collection selection")
	}
	if err := behavior.ValidateSelection(selection.Selected, available, maximum); err != nil {
		return fmt.Errorf("nativeui: invalid collection selection: %w", err)
	}
	return nil
}

func componentValues(screen *Screen) error {
	values := maps.Clone(screen.Values)
	if values == nil {
		values = make(map[string]string)
	}
	if screen.Form != nil {
		for _, field := range screen.Form.Fields {
			if field.Kind == FieldSecureText {
				continue
			}
			if value, exists := values[field.Key]; !exists {
				values[field.Key] = field.Value
			} else if field.Disabled && value != field.Value {
				return invalidComponents(map[string]string{field.Key: "This control is disabled."})
			} else if field.Kind == "slider" {
				if message := fieldValueError(field, value, false); message != "" {
					return invalidComponents(map[string]string{field.Key: message})
				}
			}
		}
	}
	if screen.List != nil {
		list := *screen.List
		for _, field := range list.Filters {
			if value, exists := values[field.Key]; exists {
				if failure := validateFieldSubmission([]Field{field}, map[string]string{field.Key: value}, false, false); len(failure) != 0 {
					return invalidComponents(failure)
				}
			}
			values[field.Key] = field.Value
		}
		if list.SearchKey != "" {
			values[list.SearchKey] = screen.Values[list.SearchKey]
		}
		if list.Selection != nil {
			maximum, _ := behavior.SelectionMaximum(list.Selection.Maximum)
			selection, err := admitSelection(*list.Selection, values, listRows(list), maximum)
			if err != nil {
				return err
			}
			list.Selection = selection
		}
		if list.Paging != nil {
			page := values[list.Paging.Key]
			if page != "" && !behavior.SafeToken(page) {
				return invalidComponents(map[string]string{list.Paging.Key: "Invalid page token."})
			}
			if list.Paging.Next != "" {
				if _, err := (behavior.CollectionState{Page: page}).LoadMore(list.Paging.Next); err != nil {
					return fmt.Errorf("nativeui: invalid paging progression: %w", err)
				}
			}
			values[list.Paging.Key] = page
		}
		screen.List = &list
	}
	if screen.Table != nil && screen.Table.Selection != nil {
		table := *screen.Table
		selection, err := admitSelection(*table.Selection, values, tableRows(table), 1)
		if err != nil {
			return err
		}
		table.Selection = selection
		screen.Table = &table
	}
	screen.Values = values
	return nil
}

func admitSelection(selection Selection, values map[string]string, available map[string]bool, maximum int) (*Selection, error) {
	selection.Maximum = maximum
	if encoded, exists := values[selection.Key]; exists {
		selected, err := behavior.DecodeSelection(encoded, available, maximum)
		if err != nil {
			return nil, invalidComponents(map[string]string{selection.Key: err.Error()})
		}
		selection.Selected = selected
	}
	if selection.Selected == nil {
		selection.Selected = []string{}
	}
	encoded, _ := json.Marshal(selection.Selected)
	values[selection.Key] = string(encoded)
	return &selection, nil
}

func validateFieldSubmission(fields []Field, values map[string]string, required, submitSecure bool) map[string]string {
	failures := make(map[string]string)
	for _, field := range fields {
		if field.Kind == FieldSecureText && !submitSecure {
			continue
		}
		value, exists := values[field.Key]
		if !exists {
			value = field.Value
		}
		if field.Disabled {
			if value != field.Value {
				failures[field.Key] = "This control is disabled."
			}
		} else if field.ReadOnly {
			if value != field.Value {
				failures[field.Key] = "This control is read-only."
			}
		} else if message := fieldValueError(field, value, required); message != "" {
			failures[field.Key] = message
		}
	}
	return failures
}

func invalidComponents(fields map[string]string) *ActionError {
	return &ActionError{Code: "validation", Message: "Check the form and try again.", Fields: fields, Err: ErrInvalidValues}
}

func listRows(list List) map[string]bool {
	rows := list.OrderedRows()
	available := make(map[string]bool, len(rows))
	for _, row := range rows {
		available[row.ID] = !row.Disabled
	}
	return available
}

func collectionQuery(screen Screen) behavior.Values {
	query := make(behavior.Values)
	if screen.List != nil {
		if screen.List.SearchKey != "" {
			query[screen.List.SearchKey] = screen.Values[screen.List.SearchKey]
		}
		for _, field := range screen.List.Filters {
			query[field.Key] = field.Value
		}
	}
	return query
}

func authorizedQuery(screen Screen) map[string]string {
	values := map[string]string(collectionQuery(screen))
	if screen.List != nil && screen.List.Paging != nil {
		values[screen.List.Paging.Key] = screen.Values[screen.List.Paging.Key]
	}
	return values
}

func omitSecureValues(screen Screen, values map[string]string) {
	if screen.Form != nil {
		for _, field := range screen.Form.Fields {
			if field.Kind == FieldSecureText {
				delete(values, field.Key)
			}
		}
	}
}

// omitSecureViewValue removes the "value" a secure view text input sends,
// so action receipts, continuations and drafts never keep it. For an action
// it applies only when action is a secure input's Action or ChangeAction;
// with an empty action, as for respond, checkpoint and other commands that
// can repeat an earlier action's values, it applies when the view has any
// secure text input.
func omitSecureViewValue(screen Screen, action string, values map[string]string) {
	if screen.View != nil && viewHasSecureInput(*screen.View, action) {
		delete(values, "value")
	}
	if screen.Composer != nil && !screen.Composer.Disabled && screen.Composer.Header != nil && viewHasSecureInput(*screen.Composer.Header, action) {
		delete(values, "value")
	}
}

// viewHasSecureInput reports whether the tree holds a secure text input
// whose Action or ChangeAction is action, or any secure text input when
// action is empty. Closed overlays count: their content can still send.
func viewHasSecureInput(node View, action string) bool {
	if node.Kind == ViewTextInput && node.Secure && (action == "" || node.Action == action || node.ChangeAction == action) {
		return true
	}
	for _, child := range node.Children {
		if viewHasSecureInput(child, action) {
			return true
		}
	}
	return false
}

func submittedComponents(screen Screen, action string, submitted map[string]string, submitSecure bool) (map[string]string, Action, error) {
	values := maps.Clone(screen.Values)
	if values == nil {
		values = make(map[string]string)
	}
	maps.Copy(values, submitted)
	failures := make(map[string]string)
	if screen.Form != nil {
		for _, field := range screen.Form.Fields {
			if field.Kind == FieldSecureText && !submitSecure {
				delete(values, field.Key)
				continue
			}
			if _, exists := submitted[field.Key]; !exists {
				values[field.Key] = field.Value
			}
		}
		maps.Copy(failures, validateFieldSubmission(screen.Form.Fields, values, true, submitSecure))
	}
	if screen.List != nil {
		list := screen.List
		maps.Copy(failures, validateFieldSubmission(list.Filters, values, true, false))
		query := collectionQuery(screen)
		nextQuery := maps.Clone(query)
		for key := range nextQuery {
			nextQuery[key] = values[key]
		}
		state := behavior.CollectionState{Query: query}
		if list.Paging != nil {
			state.Page = screen.Values[list.Paging.Key]
		}
		updated := state.WithQuery(nextQuery)
		if !maps.Equal(query, updated.Query) {
			for key, value := range nextQuery {
				if value != query[key] {
					failures[key] = "Reopen this list after changing its query; paging and selection reset."
				}
			}
		}
		if list.Paging != nil && (values[list.Paging.Key] != state.Page || values[list.Paging.Key] != updated.Page) {
			failures[list.Paging.Key] = "Reopen this list to load another page."
		}
		if list.Selection != nil {
			checkSubmittedSelection(list.Selection, listRows(*list), values, failures)
		}
	}
	if table := screen.Table; table != nil && table.Selection != nil {
		checkSubmittedSelection(table.Selection, tableRows(*table), values, failures)
	}
	definition, err := availableAction(screen, action, values)
	if err != nil {
		var failure *ActionError
		if errors.As(err, &failure) && len(failure.Fields) != 0 {
			maps.Copy(failures, failure.Fields)
		} else {
			return nil, Action{}, err
		}
	}
	if len(failures) != 0 {
		return nil, Action{}, invalidComponents(failures)
	}
	return values, definition, nil
}

func checkSubmittedSelection(selection *Selection, available map[string]bool, values, failures map[string]string) {
	selected, err := behavior.DecodeSelection(values[selection.Key], available, selection.Maximum)
	if err != nil {
		failures[selection.Key] = err.Error()
		return
	}
	encoded, _ := json.Marshal(selected)
	values[selection.Key] = string(encoded)
}

func availableAction(screen Screen, action string, values map[string]string) (Action, error) {
	if composer := screen.Composer; composer != nil && !composer.Disabled && composer.Action == action {
		// Render has already applied the ValueKey and MaxLength defaults.
		editID, identified := values[ComposerEditValueKey]
		if (!identified && composer.Edit != nil) || (editID != "" && (composer.Edit == nil || composer.Edit.ID != editID)) {
			return Action{}, invalidComponents(map[string]string{composer.ValueKey: "This edit is no longer available."})
		}
		if text, ok := values[composer.ValueKey]; ok {
			if !utf8.ValidString(text) || utf8.RuneCountInString(text) > composer.MaxLength {
				return Action{}, invalidComponents(map[string]string{composer.ValueKey: fmt.Sprintf("Shorten this message to %d characters.", composer.MaxLength)})
			}
			if composer.Multiline && !composer.AllowEmpty && strings.TrimSpace(text) == "" {
				return Action{}, invalidComponents(map[string]string{composer.ValueKey: "Type a message."})
			}
		} else if composer.Multiline {
			return Action{}, invalidComponents(map[string]string{composer.ValueKey: "Type a message."})
		}
	}
	if screen.isReorderAction(action) {
		return screen.List.moveAction(values)
	}
	identifier, rowSubmitted := values["row"]
	if rowSubmitted {
		if screen.List != nil {
			for _, row := range screen.List.OrderedRows() {
				if row.ID != identifier || row.Disabled {
					continue
				}
				for _, candidates := range [][]RowAction{row.LeadingActions, row.TrailingActions} {
					for _, candidate := range candidates {
						if candidate.ID == action {
							return Action{ID: action, Label: candidate.Label, Commit: true}, nil
						}
					}
				}
			}
		}
		return Action{}, invalidComponents(map[string]string{"row": "Choose an enabled row exposing this action."})
	}
	for _, definition := range screen.Actions {
		if definition.ID == action && definition.WindowRoute == "" {
			return definition, nil
		}
	}
	if composer := screen.Composer; composer != nil && !composer.Disabled {
		if composer.Action == action {
			return Action{ID: action, Label: cmp.Or(composer.SendLabel, "Send"), Commit: true}, nil
		}
		if paste := composer.ImagePaste; paste != nil && paste.Action == action {
			return Action{ID: action, Label: action}, nil
		}
		for _, list := range [][]ComposerAction{composer.LeadingActions, composer.TrailingActions} {
			for _, candidate := range list {
				if candidate.Disabled {
					if candidate.ID == action && candidate.Dictate == nil && candidate.ActivateTrigger == "" && len(candidate.Menu) == 0 {
						return Action{}, fmt.Errorf("%w %q", ErrUnknownAction, action)
					}
					continue
				}
				if len(candidate.Menu) > 0 {
					for _, item := range candidate.Menu {
						if !item.Disabled && item.Action != "" && item.Action == action {
							return Action{ID: action, Label: item.Label}, nil
						}
					}
					continue
				}
				if candidate.Dictate != nil || candidate.ActivateTrigger != "" {
					continue
				}
				if candidate.ID == action {
					return Action{ID: action, Label: candidate.Label}, nil
				}
			}
		}
		if composer.Header != nil && viewHasAction(*composer.Header, action) {
			return Action{ID: action, Label: action}, nil
		}
		for _, trig := range composer.Triggers {
			if trig.Action != "" && trig.Action == action {
				label := trig.Label
				if label == "" {
					label = action
				}
				return Action{ID: action, Label: label}, nil
			}
			if trig.QueryAction != "" && trig.QueryAction == action {
				label := trig.Label
				if label == "" {
					label = action
				}
				return Action{ID: action, Label: label}, nil
			}
			for _, item := range trig.Items {
				if item.Action != "" && item.Action == action {
					return Action{ID: action, Label: item.Label}, nil
				}
			}
		}
	}
	if screen.View != nil && viewHasAction(*screen.View, action) {
		return Action{ID: action, Label: action}, nil
	}
	if hook := screen.LoadEarlier; hook != nil && hook.Action == action {
		if hook.Page == "" || values[LoadEarlierPageKey] != hook.Page {
			return Action{}, invalidComponents(map[string]string{LoadEarlierPageKey: "This page is no longer the next one."})
		}
		return Action{ID: action, Label: action}, nil
	}
	if componentHasAction(screen, action) {
		return Action{ID: action, Label: action}, nil
	}
	if screen.List != nil {
		for _, row := range screen.List.OrderedRows() {
			for _, candidates := range [][]RowAction{row.LeadingActions, row.TrailingActions} {
				for _, candidate := range candidates {
					if candidate.ID == action {
						return Action{}, invalidComponents(map[string]string{"row": "Choose an enabled row exposing this action."})
					}
				}
			}
		}
	}
	return Action{}, fmt.Errorf("%w %q", ErrUnknownAction, action)
}

func (app *App) validateTabs(screen Screen) error {
	if len(screen.Tabs) > 16 || len(screen.Tabs) == 0 && screen.ActiveTab != "" {
		return errors.New("nativeui: invalid tab shell")
	}
	seen, roots := make(map[string]bool), make(map[string]bool)
	regular := 0
	for _, tab := range screen.Tabs {
		if err := app.validateTab(tab, seen, roots); err != nil {
			return err
		}
		if !tab.Sheet && len(tab.Items) == 0 {
			regular++
		}
		seen[tab.ID], roots[tab.Route] = true, true
	}
	if len(screen.Tabs) != 0 && regular == 0 {
		return errors.New("nativeui: at least one tab must not be a sheet")
	}
	if len(screen.Tabs) != 0 && !seen[screen.ActiveTab] {
		return errors.New("nativeui: active tab must identify a declared tab")
	}
	return nil
}

func (app *App) validateTab(tab Tab, seen, roots map[string]bool) error {
	if !behavior.SafeToken(tab.ID) || seen[tab.ID] || strings.TrimSpace(tab.Label) == "" || tab.Icon != "" && !behavior.SafeToken(string(tab.Icon)) {
		return errors.New("nativeui: invalid or duplicate tab")
	}
	if tab.Badge != "" && !uitext.Plain(tab.Badge, 16) {
		return errors.New("nativeui: invalid tab badge")
	}
	if tab.BadgeColor != "" && !validHexColor(tab.BadgeColor) {
		return fmt.Errorf("nativeui: invalid tab badgeColor %q", tab.BadgeColor)
	}
	root, err := app.Resolve(tab.Route)
	if err != nil {
		return fmt.Errorf("nativeui: invalid tab destination: %w", err)
	}
	if root.Path != tab.Route || strings.ContainsAny(root.Path, "{}") || roots[tab.Route] {
		return errors.New("nativeui: tabs require distinct registered literal roots")
	}
	if tab.Sheet && len(tab.Items) != 0 {
		return errors.New("nativeui: tab cannot combine sheet and items")
	}
	return app.validateTabItems(tab.Items)
}

func (app *App) validateTabItems(items []TabItem) error {
	if len(items) > 32 {
		return errors.New("nativeui: too many tab items")
	}
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		if !behavior.SafeToken(item.ID) || seen[item.ID] || !uitext.Plain(item.Label, 256) || (item.Icon != "" && !behavior.SafeToken(string(item.Icon))) {
			return errors.New("nativeui: invalid or duplicate tab item")
		}
		if item.Badge != "" && !uitext.Plain(item.Badge, 16) {
			return errors.New("nativeui: invalid tab item badge")
		}
		if _, err := app.Resolve(item.Route); err != nil {
			return fmt.Errorf("nativeui: invalid tab item destination: %w", err)
		}
		seen[item.ID] = true
	}
	return nil
}

func validateVideo(player video.Player) error {
	if err := player.Validate(); err != nil {
		return fmt.Errorf("nativeui: invalid video player: %w", err)
	}
	return nil
}

func checkScreenOperations(contract Contract, screen Screen) error {
	if screen.Video == nil {
		return nil
	}
	operation := screen.Video.RequiredOperation()
	if contract.OperationSupport(CapabilityVideo, operation) != SupportAvailable {
		return fmt.Errorf("nativeui: required capability %q operation %q is unavailable", CapabilityVideo, operation)
	}
	if screen.Video.InitialPositionMillis > 0 && contract.OperationSupport(CapabilityVideo, video.Seek) != SupportAvailable {
		return fmt.Errorf("nativeui: required capability %q operation %q is unavailable", CapabilityVideo, video.Seek)
	}
	return nil
}

// adaptScreenForContract degrades optional renderer-advertised features on a
// screen copy when the negotiated connection does not advertise them.
func adaptScreenForContract(contract Contract, screen *Screen) {
	if screen == nil || screen.Video == nil {
		return
	}
	if screen.Video.AllowPictureInPicture && contract.OperationSupport(CapabilityVideo, video.PictureInPicture) != SupportAvailable {
		player := *screen.Video
		player.AllowPictureInPicture = false
		screen.Video = &player
	}
}

func adaptResponseForContract(contract Contract, response *Response) {
	if response == nil {
		return
	}
	if nav := response.Navigation; nav != nil && nav.Kind == "replace" && contract.OperationSupport(CapabilityNavigation, "replace") != SupportAvailable {
		fallback := *nav
		fallback.Kind = "push"
		response.Navigation = &fallback
	}
	if response.Screen == nil {
		return
	}
	screen := *response.Screen
	adaptScreenForContract(contract, &screen)
	response.Screen = &screen
}
