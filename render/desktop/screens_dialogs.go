package desktop

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// sheetDialog shows the sheet's screen in a modal dialog: its content,
// then Back and the actions; the primary action confirms and Cancel or
// Close dismisses.
func (w *screens) sheetDialog(sheet nativeframe.SheetView) Dialog {
	p := sheet.Pane
	key, level := paneKey(p), p.Level
	// The sheet's content scrolls when it is taller than the window has
	// room for; its buttons stay below it.
	scrollKey := "sheet-scroll:" + bodyKey(p)
	if p.List != nil && p.List.Grid != nil {
		scrollKey = gridPrefix(p) + "scroll"
	}
	content := []Node{Scroll(scrollKey, VStack(8, w.bodyNodes(p, true, false)...))}
	var row []Node
	if p.CanGoBack {
		row = append(row, PushButton(key+"-back", Button{Label: "Back", Icon: IconBack, Press: w.controller.Back}).Width(iconButtonWidth))
	}
	row = append(row, Node{})
	primary := p.Primary
	p.Primary = nil
	row = append(row, w.actionNodes(p)...)
	if len(row) > 1 {
		content = append(content, HStack(8, row...).Height(34))
	}
	dialog := Dialog{Title: p.Heading, Content: VStack(8, content...), Cancel: sheet.Dismiss, OnCancel: w.controller.CloseSheet, Width: 560}
	if primary != nil {
		id := primary.ID
		dialog.Confirm, dialog.OnConfirm = primary.Label, func() { w.controller.Action(level, id) }
	}
	return dialog
}

// presentDialog shows a presentation: its message, the runtime's reason
// for refusing an earlier answer, the options as check boxes and the
// choices as buttons.
func (w *screens) presentDialog(p *screensPresent) Dialog {
	view := p.view
	var options []Node
	options = append(options, textLines(view.Message)...)
	options = append(options, textLines(view.Warning)...)
	for i, option := range view.Options {
		id := option.ID
		options = append(options, Checkbox(fmt.Sprintf("present-option-%d", i), Toggle{Label: option.Label, Checked: slices.Contains(p.picked, id), Disabled: option.Disabled,
			Change: func(on bool) {
				switch {
				case !view.Multiple:
					p.picked = []string{id}
				case on && !slices.Contains(p.picked, id):
					p.picked = append(p.picked, id)
				case !on:
					p.picked = slices.DeleteFunc(p.picked, func(s string) bool { return s == id })
				}
			}}))
	}
	answer := func(choice string) {
		if w.presenting == p {
			w.presenting = nil
			p.answer(choice, slices.Clone(p.picked))
		}
	}
	buttons := []Node{{}}
	for i, choice := range view.Buttons {
		id := choice.ID
		buttons = append(buttons, PushButton(fmt.Sprintf("present-choice-%d", i), Button{Label: choice.Label, Disabled: choice.Disabled, Press: func() { answer(id) }}).Width(buttonWidth(choice.Label)))
	}
	// A long list of options scrolls above the buttons.
	content := []Node{Scroll("present-scroll", VStack(8, options...)), HStack(8, buttons...).Height(34)}
	focus := ""
	if view.Default >= 0 {
		focus = fmt.Sprintf("present-choice-%d", view.Default)
	}
	return Dialog{Title: view.Title, Content: VStack(8, content...), Width: 460, Focus: focus, OnCancel: func() {
		if view.Cancellable {
			answer(view.Cancel)
		}
	}}
}

// askDialog asks whether to keep or discard a form's unsaved changes.
// Escape keeps editing.
func (w *screens) askDialog(a *screensAsk) Dialog {
	answer := func(choice string) func() {
		return func() {
			if w.asking == a {
				w.asking = nil
				a.answer(choice)
			}
		}
	}
	buttons := []Node{{}, PushButton("ask-discard", Button{Label: a.prompt.Discard, Press: answer("discard")}).Width(buttonWidth(a.prompt.Discard)),
		PushButton("ask-stay", Button{Label: a.prompt.KeepEditing, Press: answer("")}).Width(buttonWidth(a.prompt.KeepEditing))}
	if a.prompt.KeepDraft != "" {
		buttons = append(buttons, PushButton("ask-keep", Button{Label: a.prompt.KeepDraft, Press: answer("keep")}).Width(buttonWidth(a.prompt.KeepDraft)))
	}
	// Focus starts on a safe choice, never on Discard.
	focus := "ask-stay"
	if a.prompt.KeepDraft != "" {
		focus = "ask-keep"
	}
	return Dialog{Title: a.prompt.Title, Content: VStack(8, append(textLines(a.prompt.Message), HStack(8, buttons...).Height(34))...), Width: 460, OnCancel: answer(""), Focus: focus}
}

// multilines counts a form's multiline fields. A lone one takes the
// height the other fields leave.
func multilines(form *nativeframe.FormView) int {
	n := 0
	for _, field := range form.Fields {
		if field.Kind == "multiline" {
			n++
		}
	}
	return n
}

// paragraphLines estimates how many lines text wraps to at perLine
// characters a line, for a Paragraph whose height must be given.
func paragraphLines(text string, perLine int) int {
	lines := 0
	for _, line := range strings.Split(text, "\n") {
		lines += max(1, (len([]rune(line))+perLine-1)/perLine)
	}
	return lines
}

// textLines is one text node a line, since a text node draws one line.
func textLines(text string) []Node {
	if text == "" {
		return nil
	}
	var nodes []Node
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		nodes = append(nodes, Text(line).Height(24))
	}
	return nodes
}

func paneKey(p nativeframe.PaneView) string { return "pane" + strconv.Itoa(p.Level) }

func formFieldKey(p nativeframe.PaneView, field nativeframe.FieldView) string {
	if field.Kind == nativeui.FieldSecureText {
		// Input method commits and accessibility actions can arrive late.
		// A new form at the same level must get a different target.
		return paneKey(p) + "-secure-field-" + p.Key + ":" + field.Key
	}
	return paneKey(p) + "-field-" + field.Key
}

// buttonWidth fits a button to its label: about 8 logical pixels a
// character at the body size, with room for the padding.
func buttonWidth(label string) int {
	return max(72, 32+8*len([]rune(label)))
}

// toggled is chosen with index added or removed, sorted.
func toggled(chosen []int, index int, on bool) []int {
	next := slices.DeleteFunc(slices.Clone(chosen), func(i int) bool { return i == index })
	if on {
		next = append(next, index)
	}
	slices.Sort(next)
	return next
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
