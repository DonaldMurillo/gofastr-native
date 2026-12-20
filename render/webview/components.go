package webview

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strconv"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	"github.com/DonaldMurillo/gofastr/core/render"
)

func fieldControl(field nativeui.Field, identifier, marker, message string) render.HTML {
	attrs := map[string]string{"id": identifier, "name": field.Key, marker: field.Key, "class": "gfw-input",
		"placeholder": field.Placeholder, "autocomplete": "off"}
	if field.Style == "title" {
		attrs["class"] += " gfm-document-title"
	}
	if field.Required {
		attrs["aria-required"] = "true"
		if field.Kind != "toggle" && field.Kind != "slider" {
			attrs["required"] = ""
		}
	}
	if field.Disabled {
		attrs["disabled"] = ""
	}
	if field.ReadOnly {
		attrs["readonly"] = ""
	}
	if message != "" {
		attrs["aria-invalid"], attrs["aria-describedby"] = "true", identifier+"-error"
	}
	var input render.HTML
	switch field.Kind {
	case "multiline":
		attrs["rows"] = "12"
		input = render.Tag("textarea", attrs, render.Text(field.Value))
	case "select":
		options := []render.HTML{}
		hasEmpty := false
		for _, option := range field.Options {
			hasEmpty = hasEmpty || option.Value == ""
		}
		if !hasEmpty {
			placeholder := map[string]string{"value": ""}
			label := "None"
			if field.Required {
				placeholder["disabled"] = ""
				label = "Choose…"
			}
			if field.Value == "" {
				placeholder["selected"] = ""
			}
			options = append(options, render.Tag("option", placeholder, render.Text(label)))
		}
		for _, option := range field.Options {
			optionAttrs := map[string]string{"value": option.Value}
			if option.Value == field.Value {
				optionAttrs["selected"] = ""
			}
			if option.Disabled {
				optionAttrs["disabled"] = ""
			}
			options = append(options, render.Tag("option", optionAttrs, render.Text(option.Label)))
		}
		input = render.Tag("select", attrs, options...)
	case nativeui.FieldCombobox:
		selectedLabel := ""
		for _, option := range field.Options {
			if option.Value == field.Value {
				selectedLabel = option.Label
				break
			}
		}
		placeholder := field.Placeholder
		if placeholder == "" {
			placeholder = "Choose…"
		}
		listboxID := identifier + "-listbox"
		comboInputAttrs := map[string]string{
			"id":                      identifier,
			"type":                    "text",
			"class":                   "gfw-input gfw-combobox-input",
			"role":                    "combobox",
			"aria-autocomplete":       "list",
			"aria-expanded":           "false",
			"aria-controls":           listboxID,
			"autocomplete":            "off",
			"value":                   selectedLabel,
			"placeholder":             placeholder,
			"data-gfw-combobox-input": field.Key,
		}
		if field.Required {
			comboInputAttrs["aria-required"] = "true"
			comboInputAttrs["required"] = ""
		}
		if field.Disabled {
			comboInputAttrs["disabled"] = ""
		}
		if message != "" {
			comboInputAttrs["aria-invalid"] = "true"
			comboInputAttrs["aria-describedby"] = identifier + "-error"
		}
		hiddenAttrs := map[string]string{
			"type":                    "hidden",
			"name":                    field.Key,
			"value":                   field.Value,
			marker:                    field.Key,
			"data-gfw-combobox-value": "true",
		}
		if field.Disabled {
			hiddenAttrs["disabled"] = ""
		}
		controlChildren := []render.HTML{render.VoidTag("input", comboInputAttrs)}
		if !field.Required {
			clearAttrs := map[string]string{
				"type":                    "button",
				"class":                   "gfw-combobox-clear",
				"data-gfw-combobox-clear": field.Key,
				"aria-label":              "Clear " + field.Label,
			}
			if field.Value == "" || field.Disabled {
				clearAttrs["hidden"] = ""
			}
			if field.Disabled {
				clearAttrs["disabled"] = ""
			}
			controlChildren = append(controlChildren, render.Tag("button", clearAttrs, render.Text("×")))
		}
		optionItems := make([]render.HTML, 0, len(field.Options)+1)
		for index, option := range field.Options {
			itemAttrs := map[string]string{
				"id":                       identifier + "-opt-" + strconv.Itoa(index),
				"class":                    "gfw-combobox-option",
				"role":                     "option",
				"data-gfw-combobox-option": "",
				"data-gfw-value":           option.Value,
				"data-gfw-label":           option.Label,
				"aria-selected":            strconv.FormatBool(option.Value == field.Value),
			}
			if option.Disabled {
				itemAttrs["aria-disabled"] = "true"
			}
			optionItems = append(optionItems, render.Tag("li", itemAttrs, render.Text(option.Label)))
		}
		optionItems = append(optionItems, render.Tag("li", map[string]string{
			"class":                   "gfw-combobox-empty",
			"role":                    "presentation",
			"data-gfw-combobox-empty": "",
			"hidden":                  "",
		}, render.Text("No matches")))
		boxAttrs := map[string]string{
			"class":             "gfw-combobox",
			"data-gfw-combobox": field.Key,
		}
		if field.Required {
			boxAttrs["data-gfw-required"] = "true"
		}
		if field.Disabled {
			boxAttrs["data-gfw-disabled"] = "true"
		}
		input = render.Tag("div", boxAttrs,
			render.Tag("div", map[string]string{"class": "gfw-combobox-control"}, controlChildren...),
			render.VoidTag("input", hiddenAttrs),
			render.Tag("ul", map[string]string{
				"id":                        listboxID,
				"class":                     "gfw-combobox-listbox",
				"role":                      "listbox",
				"aria-label":                field.Label,
				"data-gfw-combobox-listbox": field.Key,
				"hidden":                    "",
			}, optionItems...),
			render.Tag("span", map[string]string{
				"class":                    "gfw-combobox-status",
				"role":                     "status",
				"aria-live":                "polite",
				"aria-atomic":              "true",
				"data-gfw-combobox-status": "",
			}),
		)
	case nativeui.FieldSecureText:
		attrs["type"] = "password"
		attrs["value"] = ""
		attrs["autocomplete"] = "off"
		attrs["spellcheck"] = "false"
		attrs["autocapitalize"] = "off"
		attrs["autocorrect"] = "off"
		attrs["data-gfw-secure"] = "true"
		toggleAttrs := map[string]string{
			"type":                   "button",
			"class":                  "gfw-secure-toggle",
			"data-gfw-secure-toggle": field.Key,
			"data-gfw-secure-label":  field.Label,
			"aria-controls":          identifier,
			"aria-pressed":           "false",
			"aria-label":             "Show " + field.Label,
		}
		if field.Disabled {
			toggleAttrs["disabled"] = ""
		}
		input = render.Tag("div", map[string]string{"class": "gfw-secure-control"},
			render.VoidTag("input", attrs),
			render.Tag("button", toggleAttrs, render.Text("Show")))
	case "slider":
		delete(attrs, "placeholder")
		delete(attrs, "autocomplete")
		attrs["type"] = "range"
		attrs["class"] += " gfw-slider"
		attrs["value"] = field.Value
		attrs["data-gfw-slider"] = "true"
		attrs["aria-label"] = field.Label
		attrs["aria-valuetext"] = field.Value
		minText, maxText := "0", "100"
		if field.Slider != nil {
			minText = strconv.Itoa(int(field.Slider.Min))
			maxText = strconv.Itoa(int(field.Slider.Max))
			attrs["min"] = minText
			attrs["max"] = maxText
			attrs["step"] = strconv.Itoa(field.Slider.Step)
		}
		output := render.Tag("output", map[string]string{
			"class":                  "gfw-slider-output",
			"for":                    identifier,
			"data-gfw-slider-output": field.Key,
			"aria-live":              "off",
		}, render.Text(field.Value))
		bounds := render.Tag("div", map[string]string{"class": "gfw-slider-bounds", "aria-hidden": "true"},
			render.Tag("span", nil, render.Text(minText)),
			render.Tag("span", nil, render.Text(maxText)))
		input = render.Join(
			render.Tag("div", map[string]string{"class": "gfw-slider-control"}, render.VoidTag("input", attrs), output),
			bounds,
		)
	default:
		attrs["type"], attrs["value"] = "text", field.Value
		switch field.Kind {
		case "number":
			attrs["spellcheck"] = "false"
			attrs["autocapitalize"] = "off"
			inputMode := "decimal"
			if field.Number != nil {
				attrs["data-gfw-min"] = strconv.FormatFloat(field.Number.Min, 'g', -1, 64)
				attrs["data-gfw-max"] = strconv.FormatFloat(field.Number.Max, 'g', -1, 64)
				if field.Number.Min == field.Number.Max && math.Trunc(field.Number.Min) == field.Number.Min && field.Number.Min >= 0 {
					inputMode = "numeric"
				}
			}
			attrs["inputmode"] = inputMode
		case "toggle":
			attrs["type"], attrs["value"], attrs["data-gfw-initial"] = "checkbox", "true", field.Value
			if field.Value == "true" {
				attrs["checked"] = ""
			} else if field.Value == "" {
				attrs["data-gfw-optional-empty"] = "true"
			}
		case "date", "time":
			attrs["type"] = field.Kind
			if field.Kind == "time" {
				attrs["step"] = "60"
			}
		}
		input = render.VoidTag("input", attrs)
	}
	return render.Tag("div", map[string]string{"class": "gfw-field", "data-gfw-style": field.Style, "data-gfw-kind": field.Kind},
		render.Tag("label", map[string]string{"for": identifier}, render.Text(field.Label)), input,
		render.Tag("p", map[string]string{"id": identifier + "-error", marker + "-error": field.Key, "class": "gfw-field-error"}, render.Text(message)))
}

func collectionAction(screen nativeui.Screen, action nativeui.Action) bool {
	return screen.List != nil && screen.List.Selection != nil && action.Commit && !action.Primary && !action.Leading
}

func actionControl(screen nativeui.Screen, action nativeui.Action) render.HTML {
	return render.Tag("button", map[string]string{"type": "submit", "form": "gfw-form", "name": "action", "value": action.ID,
		"formaction": ActionPath + "?" + url.Values{"route": {screen.Route}, "action": {action.ID}}.Encode()}, render.Text(action.Label))
}

func headerOverflow(screen nativeui.Screen, actions []nativeui.Action) render.HTML {
	if len(actions) == 0 {
		return ""
	}
	buttons := make([]render.HTML, 0, len(actions))
	for _, action := range actions {
		buttons = append(buttons, actionControl(screen, action))
	}
	return render.Tag("details", map[string]string{"class": "gfw-header-menu", "data-gfw-header-menu": ""},
		render.Tag("summary", map[string]string{"aria-label": "More actions"}, render.Text("•••")),
		render.Tag("div", map[string]string{"role": "group", "aria-label": "More actions"}, buttons...))
}

func listMarkup(screen nativeui.Screen, failure *nativeui.ActionError) render.HTML {
	list := screen.List
	content := []render.HTML{}
	queryURL, _ := url.ParseRequestURI(screen.Route)
	query := queryURL.Query()
	queryControls := []render.HTML{}
	query.Del(list.SearchKey)
	for _, field := range list.Filters {
		query.Del(field.Key)
	}
	if list.Selection != nil {
		query.Del(list.Selection.Key)
	}
	if list.Paging != nil {
		query.Del(list.Paging.Key)
	}
	keys := make([]string, 0, len(query))
	for key := range query {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		for _, value := range query[key] {
			queryControls = append(queryControls, hidden(key, value))
		}
	}
	if list.SearchKey != "" {
		label := list.SearchPlaceholder
		if label == "" {
			label = "Search"
		}
		queryControls = append(queryControls,
			render.Tag("label", map[string]string{"class": "gfm-sr", "for": "gfw-search"}, render.Text(label)),
			render.VoidTag("input", map[string]string{"id": "gfw-search", "type": "search", "name": list.SearchKey,
				"value": screen.Values[list.SearchKey], "placeholder": label, "enterkeyhint": "search", "data-gfw-query": list.SearchKey}))
	}
	filterControls := []render.HTML{}
	filterAttrs := map[string]string{"class": "gfw-disclosure gfw-filters", "data-gfw-filters": ""}
	for index, field := range list.Filters {
		message := ""
		if failure != nil {
			message = failure.Fields[field.Key]
		}
		if message != "" {
			filterAttrs["open"] = ""
		}
		filterControls = append(filterControls, fieldControl(field, "gfw-filter-"+strconv.Itoa(index), "data-gfw-filter", message))
	}
	if len(filterControls) != 0 {
		queryControls = append(queryControls, render.Tag("details", filterAttrs, render.Tag("summary", nil, render.Text("Filters")), render.Tag("div", map[string]string{"class": "gfw-detail-fields"}, filterControls...)))
	}
	if list.SearchKey != "" || len(list.Filters) != 0 {
		queryControls = append(queryControls, render.Tag("button", map[string]string{"type": "submit", "aria-label": "Search"},
			render.Tag("svg", map[string]string{"viewBox": "0 0 24 24", "fill": "none", "stroke": "currentColor", "stroke-width": "1.8", "aria-hidden": "true"},
				render.Tag("circle", map[string]string{"cx": "10.5", "cy": "10.5", "r": "6.5"}), render.Tag("path", map[string]string{"d": "m16 16 5 5"}))))
		content = append(content, render.Tag("form", map[string]string{"class": "gfm-search gfw-query", "role": "search",
			"method": "get", "action": queryURL.Path, "data-gfw-search": ""}, queryControls...))
	}
	tools := []render.HTML{}
	if list.Refreshable {
		tools = append(tools, render.Tag("a", map[string]string{"class": "gfw-refresh", "href": screen.Route, "data-gfw-refresh": ""}, render.Text("Refresh")))
	}
	if list.Selection != nil {
		tools = append(tools, render.Tag("button", map[string]string{"type": "button", "data-gfw-selection-toggle": "", "aria-pressed": "false"}, render.Text("Select")))
		tools = append(tools, render.Tag("button", map[string]string{"type": "button", "data-gfw-select-loaded": "", "hidden": ""}, render.Text("Select loaded")), render.Tag("button", map[string]string{"type": "button", "data-gfw-clear-selection": "", "hidden": ""}, render.Text("Clear selection")))
	}
	if len(tools) != 0 {
		content = append(content, render.Tag("div", map[string]string{"class": "gfw-collection-tools"}, tools...))
	}
	selected := map[string]bool{}
	if list.Selection != nil {
		for _, identifier := range list.Selection.Selected {
			selected[identifier] = true
		}
		toolbar := []render.HTML{render.Tag("span", map[string]string{"data-gfw-selection-count": "", "role": "status", "aria-live": "polite"}, render.Text("Select items"))}
		for _, action := range screen.Actions {
			if collectionAction(screen, action) {
				toolbar = append(toolbar, actionControl(screen, action))
			}
		}
		content = append(content, render.Tag("div", map[string]string{"class": "gfw-selection-toolbar", "role": "group", "aria-label": "Selection actions"}, toolbar...))
	}
	bodyStart := len(content)
	switch {
	case list.Grid != nil:
		content = append(content, gridMarkup(screen, list, selected))
	case len(list.Sections) != 0:
		sections := []render.HTML{}
		for _, section := range list.Sections {
			if len(section.Rows) == 0 {
				continue
			}
			rows := make([]render.HTML, 0, len(section.Rows))
			for _, row := range section.Rows {
				rows = append(rows, listRowMarkup(screen, list, row, selected))
			}
			sections = append(sections, render.Tag("section", map[string]string{"class": "gfm-list-section gfw-list-section", "data-gfw-section": section.ID, "aria-label": section.Header},
				render.Tag("h3", map[string]string{"class": "gfm-section-heading gfw-section-heading", "role": "heading", "aria-level": "3"}, render.Text(section.Header)),
				render.Tag("ul", map[string]string{"class": "gfm-list"}, rows...)))
		}
		if len(sections) == 0 {
			content = append(content, mobileui.Empty("", list.Empty, mobileui.Action{}))
		} else {
			if list.Header != "" {
				content = append(content, render.Tag("h2", map[string]string{"class": "gfm-section-heading gfw-list-title"}, render.Text(list.Header)))
			}
			content = append(content, sections...)
		}
	default:
		rows := make([]render.HTML, 0, len(list.Rows))
		for _, row := range list.Rows {
			rows = append(rows, listRowMarkup(screen, list, row, selected))
		}
		if len(rows) == 0 {
			content = append(content, mobileui.Empty("", list.Empty, mobileui.Action{}))
		} else {
			content = append(content, render.Tag("section", map[string]string{"class": "gfm-list-section", "aria-label": list.Header},
				render.Tag("h2", map[string]string{"class": "gfm-section-heading"}, render.Text(list.Header)), render.Tag("ul", map[string]string{"class": "gfm-list"}, rows...)))
		}
	}
	if list.Paging != nil && list.Paging.Next != "" {
		next := queryURL.Query()
		next.Set(list.Paging.Key, list.Paging.Next)
		label := list.Paging.Label
		if label == "" {
			label = "Load more"
		}
		content = append(content, render.Tag("a", map[string]string{"class": "gfw-load-more", "data-gfw-load-more": "", "href": queryURL.Path + "?" + next.Encode()}, render.Text(label)))
	}
	if list.Footer != "" {
		content = append(content, mobileui.Footer(list.Footer))
	}
	body := render.Tag("div", map[string]string{"data-gfw-collection-content": ""}, content[bodyStart:]...)
	content = append(content[:bodyStart], body)
	return render.Tag("div", map[string]string{"data-gfw-list": ""}, content...)
}

func listRowMarkup(screen nativeui.Screen, list *nativeui.List, row nativeui.Row, selected map[string]bool) render.HTML {
	parts := []render.HTML{}
	if list.Selection != nil {
		attrs := map[string]string{"type": "checkbox", "data-gfw-select": row.ID, "aria-label": "Select " + row.Title,
			"form": "gfw-form", "name": "_gfw_selection", "value": row.ID}
		if row.Disabled {
			attrs["disabled"] = ""
		}
		if selected[row.ID] && !row.Disabled {
			attrs["checked"] = ""
		}
		parts = append(parts, render.VoidTag("input", attrs))
	}
	linkAttrs := map[string]string{"class": "gfm-row", "href": row.Destination}
	linkTag := "a"
	if row.Disabled || row.Destination == "" {
		delete(linkAttrs, "href")
		linkTag = "div"
		if row.Disabled {
			linkAttrs["aria-disabled"] = "true"
		}
	}
	copy := []render.HTML{render.Tag("h2", nil, matchedText(row.Title, row.TitleMatches)), render.Tag("p", nil, matchedText(row.Subtitle, row.SubtitleMatches))}
	if row.Metadata != "" {
		copy = append(copy, render.Tag("span", map[string]string{"class": "gfw-row-metadata"}, render.Text(row.Metadata)))
	}
	rowContent := []render.HTML{}
	if row.Icon != "" {
		rowContent = append(rowContent, fileIcon(row.Icon))
	}
	rowContent = append(rowContent, render.Tag("div", map[string]string{"class": "gfm-row-copy"}, copy...))
	parts = append(parts, render.Tag(linkTag, linkAttrs, rowContent...))
	if list.ReorderAction != "" && !row.Disabled {
		parts = append(parts, reorderControlsMarkup(screen, list, row))
	}
	if len(row.LeadingActions)+len(row.TrailingActions) != 0 {
		buttons := []render.HTML{}
		for _, side := range []struct {
			name    string
			actions []nativeui.RowAction
		}{{"leading", row.LeadingActions}, {"trailing", row.TrailingActions}} {
			for _, action := range side.actions {
				attrs := map[string]string{"type": "submit", "form": "gfw-form", "name": "action", "value": action.ID,
					"data-gfw-row-action": action.ID, "data-gfw-row-id": row.ID, "data-gfw-side": side.name, "data-gfw-role": action.Role,
					"formaction": ActionPath + "?" + url.Values{"route": {screen.Route}, "action": {action.ID}, "row": {row.ID}}.Encode()}
				if action.FullSwipe && action.Role != "destructive" {
					attrs["data-gfw-full-swipe"] = "true"
				}
				if row.Disabled {
					attrs["disabled"] = ""
				}
				buttons = append(buttons, render.Tag("button", attrs, render.Text(action.Label)))
			}
		}
		parts = append(parts, render.Tag("details", map[string]string{"data-gfw-row-menu": row.ID, "class": "gfw-row-menu"},
			render.Tag("summary", map[string]string{"aria-label": "Actions for " + row.Title}, render.Text("•••")), render.Tag("div", nil, buttons...)))
	}
	attrs := map[string]string{"class": "gfw-row", "data-gfw-row": row.ID}
	if row.Disabled {
		attrs["data-gfw-disabled"] = "true"
	}
	return render.Tag("li", attrs, render.Tag("div", map[string]string{"class": "gfw-row-content"}, parts...))
}

func reorderControlsMarkup(screen nativeui.Screen, list *nativeui.List, row nativeui.Row) render.HTML {
	moveButton := func(direction, label, param, neighbor string) render.HTML {
		attrs := map[string]string{
			"type":             "submit",
			"form":             "gfw-form",
			"name":             "action",
			"value":            list.ReorderAction,
			"class":            "gfw-reorder-button",
			"data-gfw-reorder": direction,
			"data-gfw-row-id":  row.ID,
			"aria-label":       "Move " + row.Title + " " + direction,
		}
		if neighbor != "" {
			if direction == "up" {
				attrs["data-gfw-move-before"] = neighbor
			} else {
				attrs["data-gfw-move-after"] = neighbor
			}
			attrs["formaction"] = ActionPath + "?" + url.Values{
				"route": {screen.Route}, "action": {list.ReorderAction}, "row": {row.ID}, param: {neighbor},
			}.Encode()
		} else {
			attrs["disabled"] = ""
		}
		return render.Tag("button", attrs, render.Text(label))
	}
	return render.Tag("div", map[string]string{"class": "gfw-reorder-controls", "role": "group", "aria-label": "Reorder " + row.Title},
		moveButton("up", "Move up", "moveBefore", list.MoveNeighbor(row.ID, -1)),
		moveButton("down", "Move down", "moveAfter", list.MoveNeighbor(row.ID, 1)),
	)
}

func gridMarkup(screen nativeui.Screen, list *nativeui.List, selected map[string]bool) render.HTML {
	if len(list.Rows) == 0 {
		return mobileui.Empty("", list.Empty, mobileui.Action{})
	}
	columns := list.Grid.Columns
	if columns < 1 {
		columns = 1
	} else if columns > 6 {
		columns = 6
	}
	colsText := strconv.Itoa(columns)
	tiles := make([]render.HTML, 0, len(list.Rows))
	for _, row := range list.Rows {
		tileAttrs := map[string]string{
			"class":              "gfw-grid-tile gfw-row",
			"role":               "gridcell",
			"data-gfw-row":       row.ID,
			"data-gfw-grid-tile": row.ID,
		}
		if row.Disabled {
			tileAttrs["data-gfw-disabled"] = "true"
			tileAttrs["aria-disabled"] = "true"
		}
		if list.Selection != nil {
			tileAttrs["aria-selected"] = strconv.FormatBool(selected[row.ID] && !row.Disabled)
		}
		parts := []render.HTML{}
		if list.Selection != nil {
			checkAttrs := map[string]string{
				"type":            "checkbox",
				"data-gfw-select": row.ID,
				"aria-label":      "Select " + row.Title,
				"form":            "gfw-form",
				"name":            "_gfw_selection",
				"value":           row.ID,
			}
			if row.Disabled {
				checkAttrs["disabled"] = ""
			}
			if selected[row.ID] && !row.Disabled {
				checkAttrs["checked"] = ""
			}
			parts = append(parts, render.VoidTag("input", checkAttrs))
		}
		cardAttrs := map[string]string{"class": "gfw-grid-card"}
		cardTag := "div"
		if !row.Disabled && row.Destination != "" {
			cardTag = "a"
			cardAttrs["href"] = row.Destination
			cardAttrs["data-gfw-grid-link"] = row.ID
		} else if row.Disabled {
			cardAttrs["aria-disabled"] = "true"
		} else {
			cardAttrs["tabindex"] = "0"
		}
		cardChildren := []render.HTML{}
		if row.Icon != "" {
			cardChildren = append(cardChildren, render.Tag("div", map[string]string{"class": "gfw-grid-media"}, fileIcon(row.Icon)))
		}
		copy := []render.HTML{render.Tag("h3", map[string]string{"class": "gfw-grid-title"}, matchedText(row.Title, row.TitleMatches))}
		if row.Subtitle != "" {
			copy = append(copy, render.Tag("p", map[string]string{"class": "gfw-grid-subtitle"}, matchedText(row.Subtitle, row.SubtitleMatches)))
		}
		if row.Metadata != "" {
			copy = append(copy, render.Tag("span", map[string]string{"class": "gfw-grid-badge gfw-row-metadata"}, render.Text(row.Metadata)))
		}
		cardChildren = append(cardChildren, render.Tag("div", map[string]string{"class": "gfw-grid-copy"}, copy...))
		parts = append(parts, render.Tag(cardTag, cardAttrs, cardChildren...))
		tiles = append(tiles, render.Tag("div", tileAttrs, parts...))
	}
	label := list.Header
	if label == "" {
		label = screen.Title
	}
	if label == "" {
		label = "Grid"
	}
	children := []render.HTML{}
	if list.Header != "" {
		children = append(children, render.Tag("h2", map[string]string{"class": "gfm-section-heading"}, render.Text(list.Header)))
	}
	children = append(children, render.Tag("div", map[string]string{
		"class":                 "gfw-grid",
		"role":                  "grid",
		"data-gfw-grid":         "",
		"data-gfw-grid-columns": colsText,
		"style":                 "--gfw-grid-columns: " + colsText,
		"aria-label":            label,
	}, render.Tag("div", map[string]string{"class": "gfw-grid-row", "role": "row"}, tiles...)))
	return render.Tag("section", map[string]string{"class": "gfm-list-section gfw-grid-section", "aria-label": label}, children...)
}

func tableMarkup(screen nativeui.Screen) render.HTML {
	table := screen.Table
	rows := table.OrderedRows(table.Order)
	selected := map[string]bool{}
	if table.Selection != nil {
		for _, id := range table.Selection.Selected {
			selected[id] = true
		}
	}
	headerCells := make([]render.HTML, 0, len(table.Columns)+1)
	if table.Selection != nil {
		headerCells = append(headerCells, render.Tag("th", map[string]string{"scope": "col", "class": "gfw-table-select-col"},
			render.Tag("span", map[string]string{"class": "gfm-sr"}, render.Text("Select"))))
	}
	for _, column := range table.Columns {
		thAttrs := map[string]string{"scope": "col", "data-gfw-table-col": column.ID}
		if column.Sort != "" {
			ariaSort := "none"
			sortLabel := column.Label
			indicator := ""
			if table.Order.Column == column.ID {
				if table.Order.Descending {
					ariaSort = "descending"
					sortLabel = column.Label + ", sorted descending"
					indicator = " ↓"
				} else {
					ariaSort = "ascending"
					sortLabel = column.Label + ", sorted ascending"
					indicator = " ↑"
				}
			}
			thAttrs["aria-sort"] = ariaSort
			buttonParts := []render.HTML{render.Text(column.Label)}
			if indicator != "" {
				buttonParts = append(buttonParts, render.Tag("span", map[string]string{"class": "gfw-table-sort-indicator", "aria-hidden": "true"}, render.Text(indicator)))
			}
			headerCells = append(headerCells, render.Tag("th", thAttrs,
				render.Tag("button", map[string]string{"type": "button", "class": "gfw-table-sort", "data-gfw-table-sort": column.ID, "aria-label": sortLabel}, buttonParts...)))
		} else {
			headerCells = append(headerCells, render.Tag("th", thAttrs, render.Text(column.Label)))
		}
	}
	bodyRows := make([]render.HTML, 0, len(rows))
	for _, row := range rows {
		isSelected := !row.Disabled && selected[row.ID]
		rowAttrs := map[string]string{"class": "gfw-table-row", "data-gfw-table-row": row.ID}
		if row.Disabled {
			rowAttrs["data-gfw-disabled"] = "true"
			rowAttrs["aria-disabled"] = "true"
		} else {
			rowAttrs["tabindex"] = "0"
			rowAttrs["aria-selected"] = strconv.FormatBool(isSelected)
		}
		cells := make([]render.HTML, 0, len(row.Cells)+1)
		if table.Selection != nil {
			rowLabel := row.ID
			if len(row.Cells) > 0 && row.Cells[0] != "" {
				rowLabel = row.Cells[0]
			}
			radioAttrs := map[string]string{
				"type":                  "radio",
				"class":                 "gfw-table-radio",
				"data-gfw-table-select": row.ID,
				"form":                  "gfw-form",
				"name":                  "_gfw_selection",
				"value":                 row.ID,
				"aria-label":            "Select " + rowLabel,
			}
			if row.Disabled {
				radioAttrs["disabled"] = ""
			}
			if isSelected {
				radioAttrs["checked"] = ""
			}
			cells = append(cells, render.Tag("td", map[string]string{"class": "gfw-table-select-cell"}, render.VoidTag("input", radioAttrs)))
		}
		for cellIndex, cell := range row.Cells {
			if cellIndex == 0 && !row.Disabled && row.Destination != "" {
				cells = append(cells, render.Tag("td", nil,
					render.Tag("a", map[string]string{"class": "gfw-table-link", "href": row.Destination, "data-gfw-table-open": row.ID}, render.Text(cell))))
			} else {
				cells = append(cells, render.Tag("td", nil, render.Text(cell)))
			}
		}
		bodyRows = append(bodyRows, render.Tag("tr", rowAttrs, cells...))
	}
	children := []render.HTML{
		render.Tag("table", map[string]string{"class": "gfw-table", "data-gfw-table": ""},
			render.Tag("thead", nil, render.Tag("tr", nil, headerCells...)),
			render.Tag("tbody", nil, bodyRows...)),
	}
	if len(rows) == 0 {
		empty := table.Empty
		if empty == "" {
			empty = "No rows."
		}
		children = append(children, render.Tag("div", map[string]string{"class": "gfm-empty gfw-table-empty", "data-gfw-table-empty": "", "role": "status"},
			render.Tag("p", nil, render.Text(empty))))
	}
	label := screen.Title
	if label == "" {
		label = "Table"
	}
	return render.Tag("section", map[string]string{"class": "gfm-list-section gfw-table-section", "data-gfw-table-section": "", "aria-label": label},
		render.Tag("div", map[string]string{"class": "gfw-table-scroll", "data-gfw-table-content": ""}, children...))
}

func matchedText(text string, matches []nativeui.TextRange) render.HTML {
	runes := []rune(text)
	last := 0
	parts := []render.HTML{}
	for _, match := range matches {
		if match.Start < last || match.End <= match.Start || match.End > len(runes) {
			return render.Text(text)
		}
		parts = append(parts, render.Text(string(runes[last:match.Start])), render.Tag("mark", nil, render.Text(string(runes[match.Start:match.End]))))
		last = match.End
	}
	parts = append(parts, render.Text(string(runes[last:])))
	return render.Join(parts...)
}

func tabMarkup(screen nativeui.Screen) render.HTML {
	tabs := []render.HTML{}
	for _, tab := range screen.Tabs {
		attrs := map[string]string{"href": tab.Route, "data-gfw-tab": tab.ID}
		if tab.ID == screen.ActiveTab {
			attrs["aria-current"] = "page"
		}
		tabs = append(tabs, render.Tag("a", attrs, tabSymbol(tab.Icon), render.Text(tab.Label)))
	}
	return render.Tag("nav", map[string]string{"class": "gfw-tabs", "aria-label": "App tabs"}, tabs...)
}

func tabSymbol(icon nativeui.Icon) render.HTML {
	path := "M5 3h14v18H5zM8 8h8M8 12h8M8 16h5"
	switch icon {
	case nativeui.IconFile:
		path = "M3 6h7l2 2h9v12H3z"
	case nativeui.IconDevice:
		path = "M8 2h8a1 1 0 0 1 1 1v18a1 1 0 0 1-1 1H8a1 1 0 0 1-1-1V3a1 1 0 0 1 1-1M10 18h4"
	case nativeui.IconBuild:
		path = "M3 7l9-4 9 4-9 4zM3 7v10l9 4 9-4V7M12 11v10"
	case nativeui.IconSettings, nativeui.IconInfo:
		path = "M12 8a4 4 0 1 0 0 8 4 4 0 0 0 0-8M12 2v3m0 14v3M2 12h3m14 0h3M5 5l2 2m10 10 2 2M5 19l2-2M17 7l2-2"
	}
	return render.Tag("svg", map[string]string{"aria-hidden": "true", "data-gfw-tab-icon": string(icon), "viewBox": "0 0 24 24", "fill": "none", "stroke": "currentColor", "stroke-width": "1.7", "stroke-linecap": "round", "stroke-linejoin": "round"}, render.Tag("path", map[string]string{"d": path}))
}

func selectionJSON(selected []string) string {
	if selected == nil {
		selected = []string{}
	}
	encoded, _ := json.Marshal(selected)
	return string(encoded)
}

func progressMarkup(progress *nativeui.Progress) render.HTML {
	if progress == nil {
		return ""
	}
	value := progress.Value
	if value < 0 {
		value = 0
	}
	if progress.Max > 0 && value > progress.Max {
		value = progress.Max
	}
	percent := 0
	if progress.Max > 0 {
		percent = int(math.Round(float64(value) * 100 / float64(progress.Max)))
	}
	summary := fmt.Sprintf("%d of %d (%d%%)", value, progress.Max, percent)
	barAttrs := map[string]string{
		"class":                 "gfw-progress-bar",
		"data-gfw-progress-bar": "",
		"aria-labelledby":       "gfw-progress-label",
		"aria-label":            progress.Label,
		"aria-valuetext":        summary,
	}
	if progress.Max > 0 {
		barAttrs["max"] = strconv.Itoa(int(progress.Max))
		barAttrs["value"] = strconv.Itoa(int(value))
	}
	return render.Tag("section", map[string]string{
		"class":             "gfw-progress",
		"data-gfw-progress": "",
		"aria-label":        progress.Label,
	},
		render.Tag("div", map[string]string{"class": "gfw-progress-header"},
			render.Tag("span", map[string]string{"class": "gfw-progress-label", "id": "gfw-progress-label", "data-gfw-progress-label": ""}, render.Text(progress.Label)),
			render.Tag("span", map[string]string{"class": "gfw-progress-status", "data-gfw-progress-status": ""}, render.Text(summary))),
		render.Tag("progress", barAttrs))
}

type richTextRun struct {
	Text string `json:"text"`
	Bold bool   `json:"bold"`
}

func richTextMarkup(spans nativeui.RichText) render.HTML {
	runs := make([]richTextRun, 0, len(spans))
	for _, span := range spans {
		if span.Text == "" {
			continue
		}
		if len(runs) > 0 && runs[len(runs)-1].Bold == span.Bold {
			runs[len(runs)-1].Text += span.Text
		} else {
			runs = append(runs, richTextRun{Text: span.Text, Bold: span.Bold})
		}
	}
	parts := make([]render.HTML, 0, len(runs))
	for _, run := range runs {
		if run.Bold {
			parts = append(parts, render.Tag("strong", nil, render.Text(run.Text)))
		} else {
			parts = append(parts, render.Text(run.Text))
		}
	}
	signature, _ := json.Marshal(runs)
	return render.Tag("div", map[string]string{
		"class":                        "gfw-text gfw-rich-text",
		"data-gfw-rich-text":           "",
		"data-gfw-rich-text-signature": string(signature),
	}, parts...)
}
