package linux

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// view is what the GTK window shows for one frame. mapFrame builds it
// without calling GTK, so the mapping is tested on every operating
// system; window_linux.go turns it into widgets.
type view struct {
	// Title is the window title, which the header bar shows.
	Title string
	// Back shows the header bar's Back button; Alt+Left does the same.
	// BackCloses makes it close the sheet instead of going back.
	Back       bool
	BackCloses bool
	Busy       bool
	// Buttons go at the end of the header bar, in screen order.
	Buttons []button
	// Menu holds the actions without an icon, in the header bar's More
	// menu.
	Menu []button
	// Tabs fill the stack sidebar; none hides it. ActiveTab is an index
	// into Tabs, or -1.
	Tabs      []tab
	ActiveTab int
	// TabsLocked disables the sidebar while a sheet is open: the sheet
	// is modal.
	TabsLocked bool
	Content    content
	// Status is the line under the content: progress, errors and the
	// controller's notices.
	Status string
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

// content is the screen under the header bar.
type content struct {
	// Key changes when a different screen instance is shown; the window
	// then moves the keyboard focus to it.
	Key   string
	Level int
	// Notice says what this window does not draw yet.
	Notice string
	Prompt string
	// List is set when the screen has a list; Rows may still be empty,
	// and then Empty is shown in its place.
	List   bool
	Header string
	Rows   []row
	Empty  string
	Footer string
	Text   string
	// Form is the screen's form, drawn as editable widgets, or nil.
	Form *form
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

// field is one form field.
type field struct {
	Key   string
	Label string
	// Kind is text, multiline, toggle, select, date or time.
	Kind        string
	Placeholder string
	Value       string
	Error       string
	Options     []option
	Required    bool
	Disabled    bool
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

// row is one list row. Only an Enabled row opens a screen.
type row struct {
	Title   string
	Detail  string
	Enabled bool
}

// Notices for the parts of a screen this step does not draw.
const (
	noticeSearch   = "Search is not available in this window yet."
	noticeFilters  = "Filters are not available in this window yet."
	noticePaging   = "Only the first page of this list is shown in this window yet."
	noticeMultiple = "Selecting several rows is not available in this window yet."
	noticeSheet    = "This screen opens as a sheet, which this window shows in place for now."
)

// mapFrame maps a frame to what the window shows. The window draws one
// pane: the top screen, or the sheet's screen when a sheet is open.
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
	var notices []string
	if frame.Sheet != nil {
		pane = frame.Sheet.Pane
		if pane.Heading != "" {
			v.Title = pane.Heading
		}
		v.Back, v.TabsLocked = true, true
		v.BackCloses = !pane.CanGoBack
		notices = append(notices, noticeSheet)
	} else {
		v.Back = pane.CanGoBack
	}
	for _, command := range pane.Commands {
		v.Buttons = append(v.Buttons, button{ID: command.ID, Label: command.Label, Icon: Icons[command.Icon], Suggested: command.Primary})
	}
	if pane.Primary != nil {
		v.Buttons = append(v.Buttons, button{ID: pane.Primary.ID, Label: pane.Primary.Label, Suggested: true})
	}
	for _, more := range pane.More {
		v.Menu = append(v.Menu, button{ID: more.ID, Label: more.Label})
	}
	c := content{Key: pane.Key, Level: pane.Level, Prompt: pane.Prompt, Text: pane.Text}
	if list := pane.List; list != nil {
		c.List, c.Header, c.Footer, c.Empty = true, list.Header, list.Footer, list.Empty
		for _, r := range list.Rows {
			c.Rows = append(c.Rows, row{Title: r.Title, Detail: r.Detail, Enabled: r.Enabled})
		}
		if list.Search != nil {
			notices = append(notices, noticeSearch)
		}
		if len(list.Filters) > 0 {
			notices = append(notices, noticeFilters)
		}
		if list.More != "" {
			notices = append(notices, noticePaging)
		}
		if list.Multiple {
			notices = append(notices, noticeMultiple)
		}
	}
	if pane.Form != nil {
		c.Form = mapForm(*pane.Form)
	}
	c.Notice = strings.Join(notices, " ")
	v.Content = c
	return v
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
			Required: spec.Required, Disabled: spec.Disabled, Title: spec.Title, Detail: spec.Detail,
			Full: f.Document && !spec.Detail && (spec.Title || spec.Kind == "multiline")}
		for _, o := range spec.Options {
			mapped.Options = append(mapped.Options, option{Value: o.Value, Label: o.Label, Disabled: o.Disabled})
		}
		out.Fields = append(out.Fields, mapped)
	}
	return out
}

// shape is c without what changes while the person types: form values,
// errors, status and version. The window rebuilds the content only when
// the shape changes, and updates a form in place otherwise.
func (c content) shape() content {
	if c.Form == nil {
		return c
	}
	f := *c.Form
	f.Version, f.Status = 0, ""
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
		if (fl.Kind == "text" || fl.Kind == "multiline") && fl.Value == "" {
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
