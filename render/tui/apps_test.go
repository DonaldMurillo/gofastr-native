package tui

import (
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/examples/notes/notesnative"
	"github.com/DonaldMurillo/gofastr-native/tui/input"
)

func TestNotesAppTerminalWorkflow(t *testing.T) {
	app := App{
		Name:    "Notes",
		ID:      "com.example.notes.tui.test",
		Start:   notesnative.Start,
		Stop:    notesnative.Stop,
		Root:    notesnative.Root,
		Command: notesnative.Command,
	}

	s := NewSession(app, Options{SplitWidth: 110})
	s.Start(t.TempDir())
	defer func() {
		if err := s.Shutdown(); err != nil {
			t.Errorf("shutdown: %v", err)
		}
	}()

	// Narrow layout: single-pane Notes list with tabs.
	s.Render(90, 26)
	if !s.Controller().Started() {
		t.Fatalf("Notes failed to start:\n%s", s.ScreenText())
	}
	screen := s.ScreenText()
	for _, want := range []string{"Notes", "Files", "Settings"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("Notes root missing %q:\n%s", want, screen)
		}
	}

	// Open New note form.
	s.Controller().Action(0, "new")
	s.Render(90, 26)
	if s.Controller().Depth() != 2 {
		t.Fatalf("expected New note form at depth 2; got %d", s.Controller().Depth())
	}

	// Trigger validation error by saving an empty note.
	s.Controller().Action(1, "save")
	s.Render(90, 26)
	if !strings.Contains(s.ScreenText(), "Required") {
		t.Fatalf("expected inline validation error on empty title:\n%s", s.ScreenText())
	}

	// Type title into auto-focused title field, then Tab to multiline body and type two lines.
	typeText(s, "Field report")
	s.HandleKey(keyCode(input.KeyTab))
	typeText(s, "Line one")
	s.HandleKey(keyCode(input.KeyEnter))
	typeText(s, "Line two")
	s.FlushTimers() // checkpoint draft
	s.Render(90, 26)

	state, ok := s.Controller().State(1)
	if !ok || state.Values["title"] != "Field report" || !strings.Contains(state.Values["body"], "Line one\nLine two") {
		t.Fatalf("unexpected form values after typing: %+v", state.Values)
	}

	// Press Esc to leave dirty form -> leave prompt opens; default Keep Editing stays on form.
	s.HandleKey(keyCode(input.KeyEscape))
	if s.asking == nil {
		t.Fatalf("expected leave prompt on Esc from dirty form:\n%s", s.ScreenText())
	}
	if !strings.Contains(s.ScreenText(), "Keep Editing") {
		t.Fatalf("leave prompt missing Keep Editing:\n%s", s.ScreenText())
	}
	s.HandleKey(keyCode(input.KeyEnter))
	if s.asking != nil || s.Controller().Depth() != 2 {
		t.Fatalf("Keep Editing did not stay on form: asking=%v depth=%d", s.asking, s.Controller().Depth())
	}

	// Save note -> returns to Notes list showing the saved note.
	s.Controller().Action(1, "save")
	s.Render(90, 26)
	if s.Controller().Depth() != 1 {
		t.Fatalf("expected return to Notes list after save; depth=%d screen:\n%s", s.Controller().Depth(), s.ScreenText())
	}
	if !strings.Contains(s.ScreenText(), "Field report") {
		t.Fatalf("saved note missing from list:\n%s", s.ScreenText())
	}

	// Open saved note via Enter on list row, make unsaved edit, Esc -> Keep Draft.
	s.HandleKey(keyCode(input.KeyEnter))
	if s.Controller().Depth() != 2 {
		t.Fatalf("Enter on saved note did not open detail; depth=%d", s.Controller().Depth())
	}
	s.Controller().Edit(1, "body", "Line one\nLine two\nDraft line")
	s.FlushTimers()
	s.Render(90, 26)
	s.HandleKey(keyCode(input.KeyEscape))
	if s.asking == nil {
		t.Fatal("expected leave prompt for edited saved note")
	}
	// Move right from Keep Editing to Keep Draft and press Enter.
	s.HandleKey(keyCode(input.KeyRight))
	s.HandleKey(keyCode(input.KeyEnter))
	if s.Controller().Depth() != 1 {
		t.Fatalf("Keep Draft should return to list; depth=%d", s.Controller().Depth())
	}

	// Reopen the note -> draft recovery notice and kept draft text appear.
	s.HandleKey(keyCode(input.KeyEnter))
	reopened := s.ScreenText()
	state, _ = s.Controller().State(1)
	if !strings.Contains(state.Values["body"], "Draft line") {
		t.Fatalf("reopened note did not recover kept draft: %+v", state.Values)
	}
	if !strings.Contains(strings.ToLower(reopened), "draft") {
		t.Fatalf("reopened note missing draft recovery notice:\n%s", reopened)
	}

	// Discard changes via Esc -> Right -> Right -> Enter.
	s.HandleKey(keyCode(input.KeyEscape))
	s.HandleKey(keyCode(input.KeyRight)) // Keep Draft
	s.HandleKey(keyCode(input.KeyRight)) // Discard Changes
	s.HandleKey(keyCode(input.KeyEnter))
	if s.Controller().Depth() != 1 {
		t.Fatalf("Discard should return to list; depth=%d", s.Controller().Depth())
	}

	// Open About Notes modal sheet and dismiss with Esc.
	s.Controller().Action(0, "about")
	s.Render(90, 26)
	if s.Frame().Sheet == nil {
		t.Fatal("expected About Notes sheet to open")
	}
	if !strings.Contains(s.ScreenText(), "About Notes") {
		t.Fatalf("sheet text missing About Notes:\n%s", s.ScreenText())
	}
	s.HandleKey(keyCode(input.KeyEscape))
	if s.Frame().Sheet != nil {
		t.Fatal("Esc did not dismiss About Notes sheet")
	}

	// Switch to Settings tab and resize wide <-> narrow.
	s.Controller().OpenTab(2)
	s.Render(90, 26)
	if !strings.Contains(s.ScreenText(), "Settings") {
		t.Fatalf("Settings tab did not render:\n%s", s.ScreenText())
	}
	s.Resize(124, 30)
	if !s.Wide() {
		t.Fatal("expected wide layout at 124 cols")
	}
	s.Resize(74, 22)
	if s.Wide() {
		t.Fatal("expected narrow layout at 74 cols")
	}
}

func TestGalleryAppTerminalWorkflow(t *testing.T) {
	var copied string
	app := App{
		Name:    "Gallery",
		ID:      "com.example.gallery.tui.test",
		Start:   gallerynative.Start,
		Stop:    gallerynative.Stop,
		Root:    gallerynative.Root,
		Command: gallerynative.Command,
	}

	s := NewSession(app, Options{
		SplitWidth: 110,
		ClipboardWrite: func(text string) bool {
			copied = text
			return true
		},
		ClipboardRead: func() (string, error) { return "host-clip", nil },
	})
	s.Start(t.TempDir())
	defer func() {
		if err := s.Shutdown(); err != nil {
			t.Errorf("shutdown: %v", err)
		}
	}()

	s.Render(92, 28)
	if !s.Controller().Started() {
		t.Fatalf("Gallery failed to start:\n%s", s.ScreenText())
	}
	if !strings.Contains(s.ScreenText(), "Form fields") {
		t.Fatalf("Gallery Controls tab missing Form fields:\n%s", s.ScreenText())
	}

	// 1. Open Form fields (row 0), edit name/subscribe, save, verify announcement, go back.
	s.HandleKey(keyCode(input.KeyEnter))
	if s.Controller().Depth() != 2 {
		t.Fatalf("expected Form fields at depth 2; got %d", s.Controller().Depth())
	}
	s.Controller().Edit(1, "name", "Terminal Gallery")
	s.Controller().Edit(1, "subscribe", "true")
	s.Controller().Action(1, "save")
	s.Render(92, 28)
	if !strings.Contains(s.ScreenText(), "Saved") && !strings.Contains(s.Frame().Status, "Saved") {
		t.Fatalf("expected save status; frame status=%q\n%s", s.Frame().Status, s.ScreenText())
	}
	s.HandleKey(keyCode(input.KeyEscape))
	if s.Controller().Depth() != 1 {
		t.Fatalf("Esc did not return from Form fields; depth=%d", s.Controller().Depth())
	}

	// 2. Open Slider (find its index dynamically so platform rows don't break index).
	openRowByTitle := func(title string) {
		t.Helper()
		frame := s.Frame()
		if len(frame.Panes) == 0 || frame.Panes[0].List == nil {
			t.Fatalf("no list on screen while looking for %q", title)
		}
		for i, row := range frame.Panes[0].List.Rows {
			if row.Title == title {
				s.Controller().OpenRow(frame.Panes[0].Level, i)
				s.Render(92, 28)
				return
			}
		}
		t.Fatalf("row %q not found in list", title)
	}

	openRowByTitle("Slider")
	if !strings.Contains(s.ScreenText(), "●") {
		t.Fatalf("Slider screen missing slider thumb:\n%s", s.ScreenText())
	}
	s.HandleKey(keyCode(input.KeyEscape))

	// 3. Open Sortable table, sort a column, verify rendered table.
	openRowByTitle("Sortable table")
	frame := s.Frame()
	if len(frame.Panes) == 0 || frame.Panes[0].Table == nil {
		t.Fatalf("expected table on Sortable table screen")
	}
	tablePane := frame.Panes[0]
	s.Controller().SortTable(tablePane.Level, tablePane.Key, tablePane.Table.Columns[0].ID)
	s.Render(92, 28)
	if !strings.Contains(s.ScreenText(), "▲") {
		t.Fatalf("sorted table missing sort indicator:\n%s", s.ScreenText())
	}
	s.HandleKey(keyCode(input.KeyEscape))

	// 4. Open Secure text field and verify masked cells.
	openRowByTitle("Secure text field")
	typeText(s, "hunter2")
	if strings.Contains(s.ScreenText(), "hunter2") {
		t.Fatalf("Gallery secure text leaked plaintext:\n%s", s.ScreenText())
	}
	if !strings.Contains(s.ScreenText(), "•••••••") {
		t.Fatalf("Gallery secure text missing mask:\n%s", s.ScreenText())
	}
	s.HandleKey(keyCode(input.KeyEscape))

	// 5. Switch to Lists tab -> Search, filter and page + Sectioned list.
	s.Controller().OpenTab(1)
	s.Render(92, 28)
	openRowByTitle("Search, filter and page")
	if s.Frame().Panes[0].List == nil || s.Frame().Panes[0].List.More == "" {
		t.Fatalf("expected Load More on browse list")
	}
	beforeRows := len(s.Frame().Panes[0].List.Rows)
	s.Controller().LoadMore(1)
	s.Render(92, 28)
	if afterRows := len(s.Frame().Panes[0].List.Rows); afterRows <= beforeRows {
		t.Fatalf("Load More did not grow rows: before=%d after=%d", beforeRows, afterRows)
	}
	s.HandleKey(keyCode(input.KeyEscape))

	openRowByTitle("Sectioned list")
	if !strings.Contains(s.ScreenText(), "──") {
		t.Fatalf("Sectioned list missing section headers:\n%s", s.ScreenText())
	}
	s.HandleKey(keyCode(input.KeyEscape))

	// 6. Switch to Feedback tab -> Multiple selection presentation (options + cancel)
	// and Effects -> Sheet and dismiss.
	s.Controller().OpenTab(2)
	s.Render(92, 28)
	openRowByTitle("Multiple selection")
	s.Controller().Action(1, s.Frame().Panes[0].Default())
	s.Render(92, 28)
	if s.presenting == nil {
		t.Fatalf("expected Multiple selection presentation modal:\n%s", s.ScreenText())
	}
	if !strings.Contains(s.ScreenText(), "[ ]") && !strings.Contains(s.ScreenText(), "[x]") {
		t.Fatalf("Multiple selection modal missing checkboxes:\n%s", s.ScreenText())
	}
	// Cancel via Esc.
	s.HandleKey(keyCode(input.KeyEscape))
	if s.presenting != nil {
		t.Fatal("Esc did not cancel dismissible presentation modal")
	}
	s.HandleKey(keyCode(input.KeyEscape))

	openRowByTitle("Effects")
	openRowByTitle("Sheet and dismiss")
	s.Controller().Action(2, s.Frame().Panes[0].Default())
	s.Render(92, 28)
	if s.Frame().Sheet == nil {
		t.Fatal("expected Sheet and dismiss modal sheet")
	}
	s.HandleKey(keyCode(input.KeyEscape))
	if s.Frame().Sheet != nil {
		t.Fatal("Esc did not dismiss Gallery sheet")
	}
	s.HandleKey(keyCode(input.KeyEscape))
	s.HandleKey(keyCode(input.KeyEscape))

	// 7. Check the negotiated matrix, clipboard and a capability refusal.
	s.Controller().OpenTab(3)
	s.Render(92, 28)
	openRowByTitle("Capability matrix")
	for _, want := range []string{"Renderer & Protocol", "tui", "Status Summary", "UI & Controls"} {
		if !strings.Contains(s.ScreenText(), want) {
			t.Fatalf("matrix missing %q:\n%s", want, s.ScreenText())
		}
	}
	s.Controller().Query(1, "q", "privacy/v1")
	s.Render(92, 28)
	if !strings.Contains(s.ScreenText(), "Privacy  Not advertised") {
		t.Fatalf("matrix search:\n%s", s.ScreenText())
	}
	s.Controller().Back()
	s.Render(92, 28)
	openRowByTitle("Clipboard")
	s.Controller().Action(1, "copy")
	s.Render(92, 28)
	if copied != "Copied from the GoFastr gallery." {
		t.Fatalf("Gallery Clipboard copy = %q, want gallery sentence; status=%q", copied, s.Frame().Status)
	}
	s.Controller().Action(1, "read")
	s.Render(92, 28)
	if !strings.Contains(s.Frame().Status, "9") && !strings.Contains(s.ScreenText(), "9") {
		t.Fatalf("Gallery Clipboard read did not report 9 UTF-8 bytes of host-clip; status=%q\n%s", s.Frame().Status, s.ScreenText())
	}
	s.HandleKey(keyCode(input.KeyEscape))

	// Protected screen requires privacy/v1 (not advertised by terminal renderer) -> refused cleanly.
	openRowByTitle("Protected screen")
	if len(s.alerts) == 0 {
		t.Fatalf("expected refusal alert for unsupported privacy/v1 screen; depth=%d", s.Controller().Depth())
	}
	// Dismiss alert with Enter.
	s.HandleKey(keyCode(input.KeyEnter))
	if len(s.alerts) != 0 {
		t.Fatal("Enter did not dismiss refusal alert")
	}
}
