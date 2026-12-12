package linux

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// view is what the GTK window shows for one frame. mapFrame builds it
// without calling GTK, so the mapping is tested on every operating
// system; window_linux.go turns it into widgets.
type view struct {
	// Title is the window title, which the header bar shows.
	Title string
	// Back shows the header bar's Back button; Alt+Left does the same.
	Back bool
	Busy bool
	// Buttons go at the end of the header bar, in screen order.
	Buttons []button
	// Menu holds the actions without an icon, in the header bar's More
	// menu.
	Menu []button
	// AppMenu holds the top screen's application menu bar, if declared.
	AppMenu appMenu
	// Tabs fill the stack sidebar; none hides it. ActiveTab is an index
	// into Tabs, or -1.
	Tabs      []tab
	ActiveTab int
	// TabsLocked disables the sidebar while a sheet is open: the sheet
	// is modal.
	TabsLocked bool
	// Content is the window's screen. It stays drawn under a sheet.
	Content content
	// Sheet is the screen in a modal dialog over the window, or nil.
	Sheet *sheet
	// Status is the line under the content: progress, errors and the
	// controller's notices.
	Status string
}

// sheet is a screen shown in a modal dialog with its own header bar:
// Back while the sheet has a screen of its own to go back to, the
// Dismiss button (Cancel for a form, Close otherwise), and the screen's
// actions with the primary one last.
type sheet struct {
	Title   string
	Back    bool
	Dismiss string
	Buttons []button
	Menu    []button
	Content content
}

// button is one header bar button or menu item. A button with an Icon
// shows only the icon, with Label as its tooltip and accessible name.
// Suggested styles it as the screen's primary action.
type button struct {
	ID        string
	Label     string
	Icon      string
	Suggested bool
}

// tab is one stack sidebar entry.
type tab struct {
	ID    string
	Label string
}

// content is one screen: the window's, or the sheet's.
type content struct {
	// Key changes when a different screen instance is shown; the window
	// then moves the keyboard focus to it. A list read again for a new
	// query or after an action has a new Key with the same Level and
	// Route, and the window updates it in place (see requeries).
	Key      string
	Level    int
	Route    string
	Prompt   string
	Progress *progressView
	// List is set when the screen has a list; Rows may still be empty,
	// and then Empty is shown in its place.
	List     bool
	ListKey  string
	Header   string
	Rows     []row
	Sections []listSection
	Items    []listItem
	Reorder  bool
	Empty    string
	Footer   string
	// Search is the search entry above the list, or nil.
	Search *search
	// Filters are the list's filters, in a bar under the search entry.
	// Their Kind is select or toggle.
	Filters []field
	// More labels the Load More button under the list; "" hides it.
	// Loading makes it insensitive while the next page is read.
	More    string
	Loading bool
	// Multiple lets the person select several rows; Chosen are the
	// selected rows' indexes.
	Multiple bool
	Chosen   []int
	// Grid is the collection grid view when the list declares GridLayout, or nil.
	Grid *gridView
	// Table is the screen's sortable table, or nil.
	Table *tableView
	// RichText is the screen's read-only rich text, or nil.
	RichText *richTextView
	// Media is an immutable snapshot, refreshed independently of the editor.
	Media []nativeframe.MediaView
	// Busy is set while a request runs or a modal sheet covers this pane.
	Busy bool
	Text string
	// Form is the screen's form, drawn as editable widgets, or nil.
	Form *form
}

// search is a list's search entry. Placeholder is also its accessible
// name.
type search struct {
	Placeholder string
	Value       string
}

// form is a form as the window draws it. The window builds its widgets
// when Key or the form's shape changes, and writes Values into them only
// when Version changes, so a frame that only echoes typing leaves the
// widgets, the caret and any input method composition alone.
type form struct {
	Key     string
	Version int
	// Document forms show their title and body full width without
	// labels, and their detail fields in an expander named DetailsTitle.
	Document     bool
	DetailsTitle string
	Fields       []field
	// Status is the line under the form: an error, the draft's state or
	// the form's own status.
	Status string
}

// field is one form field, or one list filter.
type field struct {
	Key   string
	Label string
	// Kind is text, multiline, toggle, select, date, time, number,
	// secure-text or slider.
	Kind        string
	Placeholder string
	Value       string
	Error       string
	Options     []option
	Required    bool
	Disabled    bool
	ReadOnly    bool
	Number      *nativeui.NumberRange
	Slider      *sliderSpec
	// Title is a document's title field, drawn in a larger font.
	Title bool
	// Full fields span the form without a visible label: a document's
	// title and body.
	Full bool
	// Detail fields sit in the document's details expander.
	Detail bool
}

// option is one choice of a select field. A disabled option is listed
// only while it is the field's value.
type option struct {
	Value    string
	Label    string
	Disabled bool
}

// row is one list row. Only an Enabled row opens a screen, and only a
// Selectable row joins a multiple selection.
type row struct {
	Title      string
	Detail     string
	Enabled    bool
	Selectable bool
}

// mapFrame maps a frame to what the window shows: the top screen in the
// window, and the sheet's screen in a dialog over it.
func mapFrame(frame nativeframe.Frame) view {
	v := view{Title: frame.Title, Busy: frame.Busy, Status: frame.Status, ActiveTab: frame.ActiveTab}
	for _, t := range frame.Tabs {
		v.Tabs = append(v.Tabs, tab{ID: t.ID, Label: t.Label})
	}
	if len(v.Tabs) == 0 {
		v.ActiveTab = -1
	}
	if len(frame.Panes) == 0 {
		return v
	}
	pane := frame.Panes[len(frame.Panes)-1]
	v.Back = pane.CanGoBack
	v.Buttons, v.Menu = mapActions(pane)
	v.AppMenu = projectAppMenu(frame, menuState{HasController: true, Busy: frame.Busy, Sheet: frame.Sheet != nil})
	v.Content = mapContent(pane, frame.Busy || frame.Sheet != nil)
	if s := frame.Sheet; s != nil {
		v.TabsLocked = true
		mapped := &sheet{Title: s.Pane.Heading, Back: s.Pane.CanGoBack, Dismiss: s.Dismiss, Content: mapContent(s.Pane, frame.Busy)}
		if mapped.Dismiss == "" {
			mapped.Dismiss = "Close"
		}
		mapped.Buttons, mapped.Menu = mapActions(s.Pane)
		v.Sheet = mapped
	}
	return v
}

// mapActions maps a screen's actions to header bar buttons, the primary
// action without an icon last, and the More menu.
func mapActions(pane nativeframe.PaneView) (buttons, menu []button) {
	for _, command := range pane.Commands {
		buttons = append(buttons, button{ID: command.ID, Label: command.Label, Icon: Icons[command.Icon], Suggested: command.Primary})
	}
	if pane.Primary != nil {
		buttons = append(buttons, button{ID: pane.Primary.ID, Label: pane.Primary.Label, Suggested: true})
	}
	for _, more := range pane.More {
		menu = append(menu, button{ID: more.ID, Label: more.Label})
	}
	return buttons, menu
}

// mapContent maps one screen's content. busy gates interactive row controls
// while a request is in flight or a modal sheet covers the pane.
func mapContent(pane nativeframe.PaneView, busy bool) content {
	c := content{Key: pane.Key, Level: pane.Level, Route: pane.Route, Prompt: pane.Prompt, Busy: busy, Progress: mapProgress(pane.Progress), Text: pane.Text}
	c.Media = pane.Media
	if list := pane.List; list != nil {
		c.List, c.ListKey, c.Header, c.Footer, c.Empty, c.Reorder = true, list.Key, list.Header, list.Footer, list.Empty, list.Reorder
		for _, r := range list.Rows {
			c.Rows = append(c.Rows, row{Title: r.Title, Detail: r.Detail, Enabled: r.Enabled, Selectable: list.Multiple && r.Selectable})
		}
		c.Sections, c.Items = buildListItems(list, busy)
		if s := list.Search; s != nil {
			c.Search = &search{Placeholder: s.Placeholder, Value: s.Value}
		}
		for _, filter := range list.Filters {
			label := filter.Label
			if label == "" {
				label = filter.Key
			}
			mapped := field{Key: filter.Key, Label: label, Kind: filter.Kind, Value: filter.Value}
			for _, o := range filter.Options {
				mapped.Options = append(mapped.Options, option{Value: o.Value, Label: o.Label, Disabled: o.Disabled})
			}
			c.Filters = append(c.Filters, mapped)
		}
		c.More, c.Loading, c.Multiple = list.More, list.Loading, list.Multiple
		if c.Multiple {
			c.Chosen = slices.Clone(list.Chosen)
		}
		if list.Grid != nil {
			c.Grid = mapGrid(list)
		}
	}
	if pane.Table != nil {
		c.Table = mapTable(pane.Table)
	}
	if len(pane.RichText) > 0 {
		c.RichText = mapRichText(pane.RichText)
	}
	if pane.Form != nil {
		c.Form = mapForm(*pane.Form)
	}
	return c
}

// mapForm maps a form's fields to what the window draws.
func mapForm(f nativeframe.FormView) *form {
	out := &form{Key: f.Key, Version: f.Version, Document: f.Document, DetailsTitle: f.DetailsTitle, Status: f.Status}
	for _, spec := range f.Fields {
		label := spec.Label
		if label == "" {
			label = spec.Key
		}
		mapped := field{Key: spec.Key, Label: label, Kind: spec.Kind, Placeholder: spec.Placeholder, Value: spec.Value, Error: spec.Error,
			Required: spec.Required, Disabled: spec.Disabled, ReadOnly: spec.ReadOnly, Title: spec.Title, Detail: spec.Detail,
			Full: f.Document && !spec.Detail && (spec.Title || spec.Kind == "multiline")}
		if spec.Kind == "number" && spec.Number != nil {
			bounds := *spec.Number
			mapped.Number = &bounds
		}
		if spec.Kind == "slider" {
			slider := sliderSpecFromRange(spec.Slider)
			mapped.Slider = &slider
		}
		for _, o := range spec.Options {
			mapped.Options = append(mapped.Options, option{Value: o.Value, Label: o.Label, Disabled: o.Disabled})
		}
		out.Fields = append(out.Fields, mapped)
	}
	return out
}

// shape is c without what changes while the person types or while a
// list is read again: the key; form values, errors, status and version;
// and a list's rows, texts, selection, query values and Load More state.
// The window rebuilds the content only when the shape changes, and
// updates it in place otherwise.
func (c content) shape() content {
	c.Media = nil
	c.Key, c.ListKey = "", ""
	c.Header, c.Footer, c.Empty, c.Rows, c.Sections, c.Items, c.Chosen = "", "", "", nil, nil, nil, nil
	c.More, c.Loading, c.Busy = "", false, false
	if c.Progress != nil {
		c.Progress = &progressView{}
	}
	if c.Search != nil {
		s := *c.Search
		s.Value = ""
		c.Search = &s
	}
	c.Filters = slices.Clone(c.Filters)
	for i := range c.Filters {
		c.Filters[i].Value = ""
	}
	if c.Grid != nil {
		c.Grid = &gridView{
			MinColumns: c.Grid.MinColumns,
			MaxColumns: c.Grid.MaxColumns,
			Multiple:   c.Grid.Multiple,
			Maximum:    c.Grid.Maximum,
		}
	}
	if c.Table != nil {
		cols := make([]tableColumn, len(c.Table.Columns))
		for i, col := range c.Table.Columns {
			cols[i] = tableColumn{ID: col.ID, Sortable: col.Sortable, Sort: col.Sort}
		}
		c.Table = &tableView{Columns: cols}
	}
	if c.RichText != nil {
		c.RichText = &richTextView{}
	}
	if c.Form == nil {
		return c
	}
	f := *c.Form
	f.Key, f.Version, f.Status = "", 0, ""
	f.Fields = slices.Clone(f.Fields)
	for i := range f.Fields {
		f.Fields[i].Value, f.Fields[i].Error = "", ""
	}
	c.Form = &f
	return c
}

// sameShape reports whether a and b differ only in what shape leaves out.
func sameShape(a, b content) bool {
	return reflect.DeepEqual(a.shape(), b.shape())
}

// requeries reports whether c is the list shown in was, read again for
// a search, a filter or the next page, or after an action. The window
// then keeps the search entry, the filters and the list widget, so the
// focus and the caret stay where they are.
func (c content) requeries(was content) bool {
	if c.Form != nil || was.Form != nil || c.Level != was.Level || c.Route == "" || c.Route != was.Route {
		return false
	}
	return (c.List && was.List) || (c.Table != nil && was.Table != nil)
}

// spliceRange is the change from the rows old to the rows next as one
// splice: remove removed rows at at, and insert added there. The rows
// before and after the change stay, so the list keeps their widgets, and
// a next page only adds rows at the end.
func spliceRange(old, next []row) (at, removed int, added []row) {
	for at < len(old) && at < len(next) && old[at] == next[at] {
		at++
	}
	tail := 0
	for tail < len(old)-at && tail < len(next)-at && old[len(old)-1-tail] == next[len(next)-1-tail] {
		tail++
	}
	return at, len(old) - at - tail, next[at : len(next)-tail]
}

// presentation is a presentation as the window's dialog shows it,
// following the GNOME HIG: the choices as buttons along the bottom with
// the cancel choice first and the others after it in the app's order,
// and a selection's options as check buttons for a multiple choice or
// radio buttons for a single one.
type presentation struct {
	Title   string
	Message string
	// Warning is the runtime's reason an earlier answer was refused.
	Warning string
	Buttons []choice
	// Default is the index of the button Enter presses, styled as the
	// suggested action, or -1. A presentation with no safe choice has no
	// default: the controller never makes a destructive or disabled
	// choice the default.
	Default int
	// Cancel is the answer Escape and the close button give. They do
	// nothing unless Cancellable.
	Cancel      string
	Cancellable bool
	Options     []choiceOption
	Multiple    bool
}

// choice is one presentation button.
type choice struct {
	ID          string
	Label       string
	Destructive bool
	Disabled    bool
}

// choiceOption is one option of a presentation's selection.
type choiceOption struct {
	ID       string
	Label    string
	Disabled bool
	Picked   bool
}

// mapPresent maps a presentation to the dialog.
func mapPresent(v nativeframe.PresentView) presentation {
	p := presentation{Title: v.Title, Message: v.Message, Warning: v.Warning, Default: -1, Cancel: v.Cancel, Cancellable: v.Cancellable, Multiple: v.Multiple}
	cancel := -1
	if v.Cancellable {
		cancel = slices.IndexFunc(v.Buttons, func(b nativeframe.ChoiceView) bool { return b.ID == v.Cancel })
	}
	order := make([]int, 0, len(v.Buttons))
	if cancel >= 0 {
		order = append(order, cancel)
	}
	for i := range v.Buttons {
		if i != cancel {
			order = append(order, i)
		}
	}
	for _, i := range order {
		b := v.Buttons[i]
		if i == v.Default {
			p.Default = len(p.Buttons)
		}
		p.Buttons = append(p.Buttons, choice{ID: b.ID, Label: b.Label, Destructive: b.Destructive, Disabled: b.Disabled})
	}
	picked := false
	for _, o := range v.Options {
		// A single choice shows at most one radio button on.
		on := slices.Contains(v.Picked, o.ID) && (v.Multiple || !picked)
		picked = picked || on
		p.Options = append(p.Options, choiceOption{ID: o.ID, Label: o.Label, Disabled: o.Disabled, Picked: on})
	}
	return p
}

// focus is what the dialog focuses when it opens: the default button,
// or with none the first enabled option, so Enter answers nothing until
// the person picks a button. It returns -1 for what it does not focus;
// with both -1 nothing has the focus.
func (p presentation) focus() (button, option int) {
	if p.Default >= 0 {
		return p.Default, -1
	}
	return -1, slices.IndexFunc(p.Options, func(o choiceOption) bool { return !o.Disabled })
}

// focusField is the field a newly shown form focuses, as in the Win32
// window: the first enabled empty text field (a new note's title),
// otherwise the first enabled multiline field (a saved note's body),
// otherwise the first enabled field. It returns "" when every field is
// disabled.
func (f *form) focusField() string {
	var body, first string
	for _, fl := range f.Fields {
		if fl.Disabled {
			continue
		}
		if !fl.ReadOnly && (fl.Kind == "text" || fl.Kind == "multiline" || fl.Kind == "number" || fl.Kind == nativeui.FieldSecureText) && fl.Value == "" {
			return fl.Key
		}
		if fl.Kind == "multiline" && body == "" {
			body = fl.Key
		}
		if first == "" {
			first = fl.Key
		}
	}
	if body != "" {
		return body
	}
	return first
}

// choices are the options a select field lists when its value is value:
// the enabled ones, and a disabled one only while it is the value.
func (fl field) choices(value string) []option {
	var out []option
	for _, o := range fl.Options {
		if !o.Disabled || o.Value == value {
			out = append(out, o)
		}
	}
	return out
}

// Dates and times cross the wire as text: YYYY-MM-DD and 24-hour HH:MM,
// with no time zone. parseWire reads one; ok is false for "" or a value
// in another form.
func parseWire(kind, value string) (when time.Time, ok bool) {
	layout := "2006-01-02"
	if kind == "time" {
		layout = "15:04"
	}
	when, err := time.Parse(layout, value)
	if err != nil || when.Format(layout) != value {
		return time.Time{}, false
	}
	return when, true
}

// formatWire writes a date or time in the wire form.
func formatWire(kind string, year, month, day, hour, minute int) string {
	if kind == "time" {
		return fmt.Sprintf("%02d:%02d", hour, minute)
	}
	return fmt.Sprintf("%04d-%02d-%02d", year, month, day)
}

// emptyChoice is what a date or time button shows with no value.
func (fl field) emptyChoice() string {
	if fl.Placeholder != "" {
		return fl.Placeholder
	}
	if fl.Kind == "time" {
		return "No time"
	}
	return "No date"
}

func joinBlocks(blocks ...string) string {
	var kept []string
	for _, block := range blocks {
		if strings.TrimSpace(block) != "" {
			kept = append(kept, block)
		}
	}
	return strings.Join(kept, "\n\n")
}
