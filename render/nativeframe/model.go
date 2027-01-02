// Package nativeframe turns nativeui screens into frames for desktop
// renderers. Its Controller keeps the navigation stack, talks to the
// runtime's command protocol (docs/mobile-runtime.md), which owns form
// editing and drafts, and describes what a window shows as a Frame. A
// renderer draws frames and reports what the person does; it makes no
// protocol calls of its own.
//
// Nothing here draws or calls an operating system, so it is tested on
// every operating system. render/windows draws frames with Win32 controls.
package nativeframe

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// App holds the functions a nativeui app package exports
// (cmd/gofastr-native/scaffolds/app/bind.go.tmpl).
type App struct {
	// Name is the window title shown before the first screen arrives.
	Name string
	// ID names the per-user data directory, such as %LOCALAPPDATA%\<ID>
	// on Windows.
	ID string
	// NotificationAreaIcon shows a desktop notification-area (tray) icon named
	// by Name on supported hosts (Windows and Linux GTK). Its menu offers Open,
	// Close, and any NotificationAreaMenu entries from the active screen.
	NotificationAreaIcon bool

	Start func(dataDir string) error
	Stop  func() error
	Root  func() string
	// A panic is reported to the controller as an unconfirmed outcome.
	// The controller never retries the failed command automatically.
	Command func(payload string) (string, error)
	// Handle, when set, runs commands in-process without JSON marshaling.
	// Bridge callers leave it nil and provide Command.
	Handle func(context.Context, nativeui.Command) nativeui.Reply
}

// Validate reports a missing function.
func (app App) Validate() error {
	if app.Start == nil || app.Stop == nil || app.Root == nil || (app.Command == nil && app.Handle == nil) {
		return errors.New("App needs Start, Stop, Root and Command")
	}
	return nil
}

// DesktopCapabilities returns a fresh set of features supported by both
// GTK and Win32. Hosts adjust the set according to available platform bindings.
func DesktopCapabilities() map[nativeui.Capability]nativeui.Support {
	return map[nativeui.Capability]nativeui.Support{
		nativeui.CapabilitySecondaryWindows: nativeui.SupportAvailable,
		nativeui.CapabilityNavigation:       nativeui.SupportAvailable,
		nativeui.CapabilityEditor:           nativeui.SupportAvailable,
		nativeui.CapabilityDrafts:           nativeui.SupportAvailable,
		nativeui.CapabilityAnnouncement:     nativeui.SupportAvailable,
		nativeui.CapabilityPresentation:     nativeui.SupportAvailable,
		nativeui.CapabilitySheets:           nativeui.SupportAvailable,
		nativeui.CapabilityFiles:            nativeui.SupportAvailable,
		nativeui.CapabilityLive:             nativeui.SupportAvailable,
		nativeui.CapabilityNumberField:      nativeui.SupportAvailable,
		nativeui.CapabilitySecureTextField:  nativeui.SupportAvailable,
		nativeui.CapabilitySlider:           nativeui.SupportAvailable,
		nativeui.CapabilityProgress:         nativeui.SupportAvailable,
		nativeui.CapabilityGrid:             nativeui.SupportAvailable,
		nativeui.CapabilityRichText:         nativeui.SupportAvailable,
		nativeui.CapabilityTable:            nativeui.SupportAvailable,
		nativeui.CapabilitySectionedList:    nativeui.SupportAvailable,
		nativeui.CapabilityListReorder:      nativeui.SupportAvailable,
	}
}

// Renderer describes the renderer drawing the frames.
type Renderer struct {
	// Name is the renderer's name in the runtime's hello, such as "win32".
	Name string
	// Label names it in messages: "the <Label> renderer".
	Label string
	// Capabilities are what the renderer provides. The runtime refuses
	// to open a screen that requires anything else.
	Capabilities map[nativeui.Capability]nativeui.Support
	// MediaComponent opts into shared media slots and names the compiled
	// component the renderer can draw using the same controls.
	MediaComponent string
	// FileDrop enables single-file drops when streamed files are available.
	FileDrop bool
	// MultiFilePick enables multi-file import on the stream surface.
	MultiFilePick bool
	// FolderPick enables bounded folder import on the stream surface.
	FolderPick bool
	// Bookmarks enables persistent document bookmarks on the stream surface.
	Bookmarks bool
}

// Frame is everything the window draws at one moment.
type Frame struct {
	Title     string // window caption
	Tabs      []TabView
	ActiveTab int // index into Tabs, or -1
	// Panes holds one pane, or two in master-detail: the list on the left
	// and the selected row's screen on the right.
	Panes []PaneView
	// Placeholder is the right-hand message when a list is shown in
	// master-detail with no row open.
	Placeholder string
	Status      string
	Busy        bool
	// Sheet is the screen shown in a modal dialog over the window, or nil.
	Sheet *SheetView
}

// SheetView is a modal dialog showing one screen. Its button row has
// Back (when CanGoBack), a Cancel or Close button, and the screen's
// actions with the primary one as the default.
type SheetView struct {
	Pane PaneView
	// Dismiss labels the button that closes the sheet: "Cancel" for a
	// form, "Close" otherwise.
	Dismiss string
}

// TabView is one entry in the navigation pane.
type TabView struct {
	ID    string
	Label string
	Icon  nativeui.Icon // "" when the tab has no icon
}

// PaneView is one screen mapped to controls.
type PaneView struct {
	// Level is the screen's position on the navigation stack.
	Level int
	// Key changes whenever a different screen instance is shown, so the
	// window resets the list's scroll position.
	Key string
	// Route is the screen's route. A list read again for a new query or
	// after an action keeps its Route while its Key changes, so a window
	// can keep its search box and filters in place.
	Route      string
	Heading    string
	Prompt     string
	LargeTitle bool
	CanGoBack  bool
	// Commands are icon buttons, in screen order.
	Commands []ActionView
	// Primary is the primary action when it has no icon: an accent text
	// button. A primary action with an icon is the Commands entry whose
	// Primary is set.
	Primary *ActionView
	// More holds the actions without an icon, shown in the More menu.
	More    []ActionView
	AppMenu []nativeui.MenuGroup
	// NotificationAreaMenu holds the screen's optional notification-area actions.
	NotificationAreaMenu []nativeui.MenuEntry
	List                 *ListView
	Table                *TableView
	Form                 *FormView
	Text                 string
	RichText             nativeui.RichText
	Progress             *nativeui.Progress
	Media                []MediaView
	// FileDrop identifies the screen and editor revision displayed in this pane.
	FileDrop *FileDropTarget
	// Notice says what part of the screen this window does not draw yet.
	Notice string
	// View is the screen's composable view tree when the renderer provides
	// view/v1, or nil. The controller replaces the pointer when the tree
	// changes and never modifies a tree it has handed out, so a window can
	// compare pointers to see whether the tree changed.
	View *nativeui.View
	// Theme is the screen's theme for View, or nil.
	Theme *nativeui.ScreenTheme
	// Components are the screen's extension components. View's slots mount
	// them by ID.
	Components []extension.Component
}

// Default is the action Enter runs in this pane, or "".
func (p PaneView) Default() string {
	if p.Primary != nil {
		return p.Primary.ID
	}
	for _, command := range p.Commands {
		if command.Primary {
			return command.ID
		}
	}
	return ""
}

// ActionView is one screen action.
type ActionView struct {
	ID       string
	Label    string
	Icon     nativeui.Icon // "" when the action has no icon
	Primary  bool
	Shortcut string
}

// ListView is one screen list.
type ListView struct {
	// Key identifies a sectioned list across query and live updates.
	Key        string
	Header     string
	Footer     string
	Empty      string
	Rows       []RowView
	Sections   []SectionView
	RowActions map[string][]nativeui.RowAction
	Grid       *GridView
	// Selected is the row whose screen is open beside the list, or -1.
	Selected int
	// Reorder enables single selection independent of the open detail.
	// MoveUp and MoveDown are available moves for the selected row;
	// RowMoves holds the available moves for each movable row by ID.
	Reorder          bool
	MoveUp, MoveDown *RowMoveTarget
	RowMoves         map[string]RowMoveTargets
	// Search is the search box above the list, or nil.
	Search *SearchView
	// Filters are the list's select and toggle filters, in the Filter menu.
	Filters []FieldView
	// More labels the Load More button; "" hides it.
	More string
	// Loading disables Load More while the next page is read.
	Loading bool
	// Multiple lets the person select several rows, up to Maximum (0 for
	// no limit). Chosen are the selected rows' indexes.
	Multiple bool
	Maximum  int
	Chosen   []int
}

// SectionView locates its rows in the list's flat row indexes.
type SectionView struct {
	ID, Header string
	Start, End int
}

// SearchView is a list's search box.
type SearchView struct {
	// Route is the list's screen. A reply for the same route keeps the
	// search box's newer typing.
	Route       string
	Key         string
	Placeholder string
	Value       string
}

// RowView is one list row: a title line and a secondary detail line.
type RowView struct {
	ID    string // stable identity for a sectioned, reorderable or grid row
	Title string
	// Detail is Subtitle and Metadata on one line, for a renderer that
	// shows a row as one line of columns.
	Detail   string
	Subtitle string
	// Metadata is a short trailing value, such as a state or a size.
	Metadata string
	Enabled  bool
	// Selectable rows can join a multiple selection.
	Selectable bool
}

// FormView is a form drawn as controls. The window keeps what the person
// types; it writes Values into the controls only when Key or Version
// changes, so a redraw never replaces newer typing.
type FormView struct {
	Key     string
	Version int
	// Document forms show their title and multiline fields full width and
	// their detail fields in a group that opens and closes.
	Document     bool
	DetailsTitle string
	Fields       []FieldView
	// Status is the line under the form: an error, the draft's state or
	// the form's own status.
	Status string
}

// FieldView is one form field.
type FieldView struct {
	Key         string
	Label       string
	Kind        string
	Placeholder string
	Value       string
	Error       string
	Options     []OptionView
	Required    bool
	Disabled    bool
	ReadOnly    bool
	Number      *nativeui.NumberRange
	Slider      nativeui.SliderRange
	// Title marks a document's title field, drawn in a larger font.
	Title bool
	// Detail puts the field in a document's details group.
	Detail bool
}

// OptionView is one choice of a select field.
type OptionView struct {
	Value    string
	Label    string
	Disabled bool
}

// MapScreen maps one screen to a pane.
func (r Renderer) MapScreen(screen nativeui.Screen) PaneView {
	return r.mapScreen(screen, r.mapMedia(screen), initialTableOrder(screen), initialSelection(screen))
}

func (r Renderer) mapScreen(screen nativeui.Screen, media screenMedia, order nativeui.TableOrder, picked []string) PaneView {
	pane := PaneView{Route: screen.Route, Heading: screen.Title, Prompt: screen.Prompt, LargeTitle: screen.LargeTitle}
	if reason := r.blocked(screen); reason != "" {
		pane.Text = reason
		return pane
	}
	pane.AppMenu = screen.AppMenu
	pane.NotificationAreaMenu = screen.NotificationAreaMenu
	if screen.View != nil && r.Capabilities[nativeui.CapabilityView] == nativeui.SupportAvailable {
		pane.View, pane.Theme, pane.Components = screen.View, screen.Theme, screen.Components
	}
	for _, action := range screen.Actions {
		view := ActionView{ID: action.ID, Label: action.Label, Icon: action.Icon, Primary: action.Primary, Shortcut: action.Shortcut}
		switch {
		case view.Icon != "":
			pane.Commands = append(pane.Commands, view)
		case action.Primary && pane.Primary == nil:
			pane.Primary = &view
		default:
			view.Primary = false
			pane.More = append(pane.More, view)
		}
	}
	if list := screen.List; list != nil {
		mapped := &ListView{Header: list.Header, Footer: list.Footer, Empty: list.Empty, Selected: -1, Reorder: r.reorders(list)}
		if list.Grid != nil {
			mapped.Grid = &GridView{Columns: list.Grid.Columns}
		}
		if mapped.Empty == "" {
			mapped.Empty = "Nothing here yet."
		}
		for _, row := range list.OrderedRows() {
			view := RowView{ID: row.ID, Title: row.Title, Detail: joinParts(row.Subtitle, row.Metadata),
				Subtitle: row.Subtitle, Metadata: row.Metadata,
				Enabled: !row.Disabled && row.Destination != "", Selectable: list.Selection != nil && !row.Disabled}
			if len(list.Sections) != 0 {
				view.ID = row.ID
				if !row.Disabled && len(row.LeadingActions)+len(row.TrailingActions) > 0 {
					if mapped.RowActions == nil {
						mapped.RowActions = make(map[string][]nativeui.RowAction)
					}
					mapped.RowActions[row.ID] = slices.Concat(row.LeadingActions, row.TrailingActions)
				}
			}
			mapped.Rows = append(mapped.Rows, view)
		}
		start := 0
		for _, section := range list.Sections {
			end := start + len(section.Rows)
			if end > start {
				mapped.Sections = append(mapped.Sections, SectionView{ID: section.ID, Header: section.Header, Start: start, End: end})
			}
			start = end
		}
		if list.SearchKey != "" {
			placeholder := list.SearchPlaceholder
			if placeholder == "" {
				placeholder = "Search"
			}
			mapped.Search = &SearchView{Route: screen.Route, Key: list.SearchKey, Placeholder: placeholder, Value: screen.Values[list.SearchKey]}
		}
		for _, field := range list.Filters {
			if (field.Kind != "select" && field.Kind != nativeui.FieldCombobox && field.Kind != "toggle") || field.Disabled {
				continue
			}
			view := FieldView{Key: field.Key, Label: field.Label, Kind: field.Kind, Value: field.Value}
			if value, ok := screen.Values[field.Key]; ok {
				view.Value = value
			}
			for _, option := range field.Options {
				view.Options = append(view.Options, OptionView{Value: option.Value, Label: option.Label, Disabled: option.Disabled})
			}
			mapped.Filters = append(mapped.Filters, view)
		}
		if list.Paging != nil && list.Paging.Next != "" {
			mapped.More = firstNonEmpty(list.Paging.Label, "Load More")
		}
		if list.Selection != nil {
			mapped.Multiple, mapped.Maximum = true, list.Selection.Maximum
		}
		pane.List = mapped
	}
	if table := screen.Table; table != nil && r.Capabilities[nativeui.CapabilityTable] == nativeui.SupportAvailable {
		pane.Table = mapTable(*table, order, picked)
	}
	pane.Text = screen.Text
	pane.RichText = screen.RichText
	pane.Progress = screen.Progress
	if screen.Form != nil {
		pane.Form = mapForm(*screen.Form)
	}
	pane.Media = media.groups
	if media.omitted {
		pane.Notice = joinStatus(pane.Notice, "Some content on this screen is not shown in this window yet.")
	}
	return pane
}

// blocked explains why a screen cannot be drawn, or returns "".
func (r Renderer) blocked(screen nativeui.Screen) string {
	for _, requirement := range screen.Requires {
		if r.MediaComponent != "" && requirement.Capability == nativeui.Capability(r.MediaComponent) {
			continue
		}
		if r.Capabilities[requirement.Capability] != nativeui.SupportAvailable {
			return "This screen needs " + string(requirement.Capability) + ", which the " + r.Label + " renderer does not provide yet."
		}
	}
	return ""
}

// mapForm maps a form's fields. Values come from the screen; the
// controller replaces them with the live buffer.
func mapForm(form nativeui.Form) *FormView {
	view := &FormView{Document: form.Style == "document", DetailsTitle: form.DetailsTitle, Status: form.Status}
	if view.Document && view.DetailsTitle == "" {
		view.DetailsTitle = "Details"
	}
	for _, field := range form.Fields {
		mapped := FieldView{Key: field.Key, Label: field.Label, Kind: field.Kind, Placeholder: field.Placeholder, Value: field.Value,
			Required: field.Required, Disabled: field.Disabled, ReadOnly: field.ReadOnly,
			Title: view.Document && field.Style == "title", Detail: view.Document && field.Style == "detail"}
		switch mapped.Kind {
		case "text", "multiline", "toggle", "select", nativeui.FieldCombobox, "date", "time", nativeui.FieldSecureText:
		case "number":
			if field.Number != nil {
				bounds := *field.Number
				mapped.Number = &bounds
			}
		case "slider":
			if field.Slider != nil {
				mapped.Slider = *field.Slider
			}
		default:
			mapped.Kind = "text"
		}
		for _, option := range field.Options {
			mapped.Options = append(mapped.Options, OptionView{Value: option.Value, Label: option.Label, Disabled: option.Disabled})
		}
		view.Fields = append(view.Fields, mapped)
	}
	return view
}

// formStatus is the line under a form: a message, then the draft's
// state, then the form's own status.
func formStatus(form nativeui.Form, editor *nativeui.EditorState, changed bool, message string) string {
	if message != "" {
		return message
	}
	if editor != nil && editor.Message != "" {
		return editor.Message
	}
	// A form without a draft has no draft state to report.
	if form.Draft == nil {
		return form.Status
	}
	dirty := changed || (editor != nil && editor.Dirty)
	switch {
	case dirty && editor != nil && editor.Restored && form.Draft.Restored != "":
		return form.Draft.Restored
	case dirty && !changed && editor != nil && !editor.DraftStored:
		return "Draft recovery is unavailable. Save before leaving."
	case dirty && form.Draft.Changed != "":
		return form.Draft.Changed
	case dirty:
		return "Unsaved changes"
	}
	return form.Status
}

// LeavePrompt is the question asked before leaving unsaved changes, in
// the form's own words. KeepDraft is empty for a form without a draft,
// which can only keep editing or discard.
type LeavePrompt struct {
	Title       string
	Message     string
	KeepDraft   string
	KeepEditing string
	Discard     string
}

func leavePrompt(form *nativeui.Form) LeavePrompt {
	pick := func(value, fallback string) string {
		if strings.TrimSpace(value) == "" {
			return fallback
		}
		return value
	}
	var draft nativeui.Draft
	if form != nil && form.Draft != nil {
		draft = *form.Draft
	}
	prompt := LeavePrompt{
		Title:       pick(draft.Title, "Discard your changes?"),
		Message:     pick(draft.Message, "Your changes haven't been saved."),
		KeepEditing: pick(draft.KeepEditing, "Keep Editing"),
		Discard:     pick(draft.Discard, "Discard Changes"),
	}
	if form != nil && form.Draft != nil {
		prompt.KeepDraft = pick(draft.KeepDraft, "Keep Draft")
	}
	return prompt
}

// unsupportedEffect names an action result this renderer cannot carry out.
func unsupportedEffect(result nativeui.Result) string {
	switch {
	case result.Files != nil:
		return "This action needs a file picker that this window cannot show yet."
	case result.Service != nil:
		return "This action needs a device service that this window does not provide yet."
	case result.Share != "":
		return "Sharing is not available in this window yet."
	}
	return ""
}

func joinParts(parts ...string) string  { return joinNonEmpty(" · ", parts...) }
func joinStatus(parts ...string) string { return joinNonEmpty(" ", parts...) }

func joinNonEmpty(separator string, parts ...string) string {
	var kept []string
	for _, part := range parts {
		if strings.TrimSpace(part) != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, separator)
}

// queryKeys are the values that choose what a list shows: its filters,
// search and page. Only these go with an open that changes the query.
func queryKeys(screen nativeui.Screen) []string {
	list := screen.List
	if list == nil {
		return nil
	}
	var keys []string
	for _, field := range list.Filters {
		keys = append(keys, field.Key)
	}
	if list.SearchKey != "" {
		keys = append(keys, list.SearchKey)
	}
	if list.Paging != nil {
		keys = append(keys, list.Paging.Key)
	}
	return keys
}

// queryValues are screen's query values from values.
func queryValues(screen nativeui.Screen, values map[string]string) map[string]string {
	query := map[string]string{}
	for _, key := range queryKeys(screen) {
		if value, ok := values[key]; ok {
			query[key] = value
		}
	}
	return query
}

// PresentView is a presentation as the window shows it.
type PresentView struct {
	Title   string
	Message string
	// Warning is the runtime's reason an earlier answer was refused.
	Warning string
	// Buttons are the choices in the order shown: the presentation's
	// choices, cancel-role choices last.
	Buttons []ChoiceView
	// Default is the index of the button Enter presses, or -1 for none.
	// It is never a destructive or disabled choice.
	Default int
	// Cancel is the choice Escape and the close box answer with, and
	// Cancellable says whether they are allowed.
	Cancel      string
	Cancellable bool
	// Options are the selection's options; Multiple shows check boxes,
	// otherwise radio buttons. Picked are the options shown selected.
	Options  []SelectionView
	Multiple bool
	Picked   []string
}

// ChoiceView is one presentation button.
type ChoiceView struct {
	ID          string
	Label       string
	Destructive bool
	Disabled    bool
}

// SelectionView is one option of a presentation's selection. A disabled
// option's Label carries its detail, which says why.
type SelectionView struct {
	ID       string
	Label    string
	Disabled bool
}

// presentView maps a presentation. picked, when not nil, are the options
// the person chose before an answer was refused.
func presentView(p nativeui.Presentation, warning string, picked []string) PresentView {
	view := PresentView{Title: p.Title, Message: p.Message, Warning: warning, Cancellable: p.Dismissible, Default: -1}
	var cancels []ChoiceView
	for _, choice := range p.Choices {
		button := ChoiceView{ID: choice.ID, Label: choice.Label, Destructive: choice.Role == "destructive", Disabled: choice.Disabled}
		if choice.Role == "cancel" {
			cancels = append(cancels, button)
			continue
		}
		view.Buttons = append(view.Buttons, button)
	}
	view.Buttons = append(view.Buttons, cancels...)
	if len(cancels) > 0 {
		view.Cancel, view.Cancellable = cancels[0].ID, true
	} else if p.Dismissible {
		view.Buttons = append(view.Buttons, ChoiceView{ID: "", Label: "Cancel"})
	}
	// The first choice is the default unless it is destructive or
	// disabled; then the safe way out is, if there is one.
	if len(view.Buttons) > 0 {
		first := view.Buttons[0]
		switch {
		case !first.Destructive && !first.Disabled:
			view.Default = 0
		case view.Cancellable:
			view.Default = slices.IndexFunc(view.Buttons, func(b ChoiceView) bool { return b.ID == view.Cancel && !b.Destructive })
		}
		// Desktop dialogs always have a default button, so with no safe
		// way out the first safe choice is it. A destructive choice never
		// is.
		if view.Default < 0 {
			view.Default = slices.IndexFunc(view.Buttons, func(b ChoiceView) bool { return !b.Destructive && !b.Disabled })
		}
	}
	if p.Selection != nil {
		view.Multiple = p.Selection.Multiple && p.Selection.Max != 1
		for _, option := range p.Selection.Options {
			label := option.Label
			if option.Detail != "" { // a disabled option says why
				label = option.Label + " · " + option.Detail
			}
			view.Options = append(view.Options, SelectionView{ID: option.ID, Label: label, Disabled: option.Disabled})
		}
		view.Picked = picked
		if view.Picked == nil {
			view.Picked = append([]string{}, p.Selection.Selected...)
		}
	}
	return view
}
