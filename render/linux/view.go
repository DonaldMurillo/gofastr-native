package linux

import (
	"strings"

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
}

// row is one list row. Only an Enabled row opens a screen.
type row struct {
	Title   string
	Detail  string
	Enabled bool
}

// Notices for the parts of a screen this step does not draw.
const (
	noticeForm     = "Editing is not available in this window yet; the form's fields are shown as text."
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
		notices = append(notices, noticeForm)
		c.Text = joinBlocks(c.Text, formText(*pane.Form))
	}
	c.Notice = strings.Join(notices, " ")
	v.Content = c
	return v
}

// formText shows a form's fields as text until the window draws form
// controls: one "Label: value" line a field.
func formText(form nativeframe.FormView) string {
	var lines []string
	for _, field := range form.Fields {
		value := field.Value
		switch field.Kind {
		case "toggle":
			value = "Off"
			if field.Value == "true" {
				value = "On"
			}
		case "select":
			for _, option := range field.Options {
				if option.Value == field.Value {
					value = option.Label
				}
			}
		}
		label := field.Label
		if label == "" {
			label = field.Key
		}
		lines = append(lines, label+": "+value)
	}
	if form.Status != "" {
		lines = append(lines, form.Status)
	}
	return strings.Join(lines, "\n")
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
