// Package windows is the native Windows renderer for nativeui screens. It
// draws each screen with Win32 common controls and calls the app package's
// Start, Stop, Root and Command functions in the same process. Every screen
// is opened through the runtime's command protocol (docs/mobile-runtime.md),
// which owns form editing and drafts.
//
// The screen-to-control mapping and the controller have no Win32 calls, so
// they are tested on every operating system. The window itself is in
// window_windows.go.
package windows

import (
	"errors"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// App holds the functions a nativeui app package exports
// (cmd/gofastr-native/scaffolds/app/bind.go.tmpl).
type App struct {
	// Name is the window title shown before the first screen arrives.
	Name string
	// ID names the per-user data directory, %LOCALAPPDATA%\<ID>.
	ID string

	Start   func(dataDir string) error
	Stop    func() error
	Root    func() string
	Command func(payload string) (string, error)
}

func (app App) validate() error {
	if app.Start == nil || app.Stop == nil || app.Root == nil || app.Command == nil {
		return errors.New("windows: App needs Start, Stop, Root and Command")
	}
	return nil
}

// RendererName is the name this renderer gives in the runtime's hello.
const RendererName = "win32"

// advertised lists the capabilities this renderer provides. The runtime
// refuses to open a screen that requires anything else.
var advertised = map[nativeui.Capability]nativeui.Support{
	nativeui.CapabilityNavigation:   nativeui.SupportAvailable,
	nativeui.CapabilityEditor:       nativeui.SupportAvailable,
	nativeui.CapabilityDrafts:       nativeui.SupportAvailable,
	nativeui.CapabilityAnnouncement: nativeui.SupportAvailable,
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
}

// TabView is one entry in the navigation pane.
type TabView struct {
	ID    string
	Label string
	Glyph rune // 0 when the tab has no icon
}

// PaneView is one screen mapped to controls.
type PaneView struct {
	// Level is the screen's position on the navigation stack.
	Level int
	// Key changes whenever a different screen instance is shown, so the
	// window resets the list's scroll position.
	Key        string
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
	More []ActionView
	List *ListView
	Form *FormView
	Text string
	// Notice says what part of the screen this window does not draw yet.
	Notice string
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
	ID      string
	Label   string
	Glyph   rune
	Primary bool
}

// ListView is one screen list.
type ListView struct {
	Header string
	Footer string
	Empty  string
	Rows   []RowView
	// Selected is the row whose screen is open beside the list, or -1.
	Selected int
}

// RowView is one list row: a title line and a secondary detail line.
type RowView struct {
	Title   string
	Detail  string
	Enabled bool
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
	Kind        string // text, multiline, toggle, select, date or time
	Placeholder string
	Value       string
	Error       string
	Options     []OptionView
	Required    bool
	Disabled    bool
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

// Glyphs map nativeui icons to code points shared by Segoe Fluent Icons
// and Segoe MDL2 Assets.
var Glyphs = map[nativeui.Icon]rune{
	nativeui.IconCompose:  0xE70F, // Edit
	nativeui.IconInfo:     0xE946, // Info
	nativeui.IconShare:    0xE72D, // Share
	nativeui.IconFile:     0xE8A5, // Document
	nativeui.IconPhoto:    0xE91B, // Photo
	nativeui.IconAudio:    0xE8D6, // Audio
	nativeui.IconNotes:    0xE70B, // QuickNote
	nativeui.IconSettings: 0xE713, // Setting
	nativeui.IconRefresh:  0xE72C, // Refresh
	nativeui.IconDevice:   0xE8EA, // CellPhone
	nativeui.IconBuild:    0xE7B8, // Package
}

// Glyphs the window draws for its own buttons.
const (
	GlyphBack rune = 0xE72B
	GlyphMore rune = 0xE712
)

// MapScreen maps one screen to a pane.
func MapScreen(screen nativeui.Screen) PaneView {
	pane := PaneView{Heading: screen.Title, Prompt: screen.Prompt, LargeTitle: screen.LargeTitle}
	if reason := blocked(screen); reason != "" {
		pane.Text = reason
		return pane
	}
	for _, action := range screen.Actions {
		view := ActionView{ID: action.ID, Label: action.Label, Glyph: Glyphs[action.Icon], Primary: action.Primary}
		switch {
		case view.Glyph != 0:
			pane.Commands = append(pane.Commands, view)
		case action.Primary && pane.Primary == nil:
			pane.Primary = &view
		default:
			view.Primary = false
			pane.More = append(pane.More, view)
		}
	}
	if list := screen.List; list != nil {
		mapped := &ListView{Header: list.Header, Footer: list.Footer, Empty: list.Empty, Selected: -1}
		if mapped.Empty == "" {
			mapped.Empty = "Nothing here yet."
		}
		for _, row := range list.Rows {
			mapped.Rows = append(mapped.Rows, RowView{Title: row.Title, Detail: joinParts(row.Subtitle, row.Metadata), Enabled: !row.Disabled && row.Destination != ""})
		}
		pane.List = mapped
	}
	pane.Text = screen.Text
	if screen.Form != nil {
		pane.Form = mapForm(*screen.Form)
	}
	if len(screen.Components) > 0 || len(screen.Images) > 0 || len(screen.Attachments) > 0 || screen.FilePreview != nil {
		pane.Notice = joinStatus(pane.Notice, "Some content on this screen is not shown in this window yet.")
	}
	return pane
}

// blocked explains why a screen cannot be drawn, or returns "".
func blocked(screen nativeui.Screen) string {
	for _, requirement := range screen.Requires {
		if advertised[requirement.Capability] != nativeui.SupportAvailable {
			return "This screen needs " + string(requirement.Capability) + ", which the Windows renderer does not provide yet."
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
			Required: field.Required, Disabled: field.Disabled,
			Title: view.Document && field.Style == "title", Detail: view.Document && field.Style == "detail"}
		switch mapped.Kind {
		case "text", "multiline", "toggle", "select", "date", "time":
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
	case result.Presentation != nil:
		return "This action needs a dialog that this window cannot show yet."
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
