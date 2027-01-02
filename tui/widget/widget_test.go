package widget

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/tui/cell"
	"github.com/DonaldMurillo/gofastr-native/tui/input"
	"github.com/DonaldMurillo/gofastr-native/tui/layout"
	"github.com/DonaldMurillo/gofastr-native/tui/uni"
	"github.com/DonaldMurillo/gofastr-native/tui/view"
	"github.com/DonaldMurillo/gofastr-native/tui/vt"
	"golang.org/x/image/bmp"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

type harness struct {
	t    *testing.T
	tree *view.Tree
	buf  *cell.Buffer
	root func() view.Element
	now  time.Time
	cur  cell.Cursor
}

func newHarness(t *testing.T, w, h int, root func() view.Element) *harness {
	t.Helper()
	hs := &harness{t: t, tree: view.NewTree(uni.Graphemes), buf: cell.NewBuffer(w, h), root: root, now: time.Unix(0, 0)}
	hs.tree.Now = func() time.Time { return hs.now }
	hs.frame()
	return hs
}

func (h *harness) frame() { h.cur = h.tree.Frame(h.root(), h.buf) }

func (h *harness) send(events ...input.Event) {
	for _, e := range events {
		h.tree.Dispatch(e)
		h.now = h.now.Add(time.Second)
		h.frame()
	}
}

func (h *harness) lines() []string {
	var out []string
	for y := 0; y < h.buf.Height(); y++ {
		var b strings.Builder
		for x := 0; x < h.buf.Width(); x++ {
			if c := h.buf.At(x, y); !c.IsContinuation() {
				b.WriteString(c.Text)
			}
		}
		out = append(out, strings.TrimRight(b.String(), " "))
	}
	return out
}

func (h *harness) want(want ...string) {
	h.t.Helper()
	got := h.lines()
	for len(got) > len(want) && got[len(got)-1] == "" {
		got = got[:len(got)-1]
	}
	if !slices.Equal(got, want) {
		h.t.Fatalf("screen:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func key(code input.KeyCode) input.Key { return input.Key{Code: code} }

func ch(r rune) input.Key { return input.Key{Code: input.KeyRune, Rune: r} }

func ctrl(r rune) input.Key {
	return input.Key{Code: input.KeyRune, Rune: r, Mods: input.ModCtrl}
}

func typed(s string) []input.Event {
	var out []input.Event
	for _, r := range s {
		out = append(out, ch(r))
	}
	return out
}

func press(x, y int) input.Mouse {
	return input.Mouse{X: x, Y: y, Button: input.ButtonLeft, Action: input.MousePress}
}

func drag(x, y int) input.Mouse {
	return input.Mouse{X: x, Y: y, Button: input.ButtonLeft, Action: input.MouseDrag}
}

func release(x, y int) input.Mouse {
	return input.Mouse{X: x, Y: y, Button: input.ButtonLeft, Action: input.MouseRelease}
}

func click(x, y int) []input.Event { return []input.Event{press(x, y), release(x, y)} }

func wheelDown(x, y int) input.Mouse {
	return input.Mouse{X: x, Y: y, Button: input.ButtonWheelDown, Action: input.MousePress}
}

func TestTextWrapsAndTruncates(t *testing.T) {
	h := newHarness(t, 10, 4, func() view.Element {
		return Column(Paragraph("the quick brown fox"), view.E(Text{Spans: []Span{{Text: "truncated text"}}, Ellipsis: true}))
	})
	h.want("the quick", "brown fox", "truncated…")
}

func TestTextWrapBreaksLongWords(t *testing.T) {
	h := newHarness(t, 4, 3, func() view.Element { return Paragraph("abcdefghij") })
	h.want("abcd", "efgh", "ij")
}

func TestFlexDistributesTheMainAxis(t *testing.T) {
	h := newHarness(t, 12, 1, func() view.Element {
		return Row(Fixed(3, Label("abcdef")), Grow(1, view.E(Text{Spans: []Span{{Text: "mid"}}, Align: layout.Center})), Label("end"))
	})
	h.want("abc mid  end")
}

func TestFlexGapAndColumn(t *testing.T) {
	h := newHarness(t, 5, 4, func() view.Element {
		return view.E(Flex{Dir: Vertical, Gap: 1}, Label("a"), Label("b"))
	})
	h.want("a", "", "b")
}

func TestPanelDrawsBorderAndTitle(t *testing.T) {
	h := newHarness(t, 12, 3, func() view.Element { return Panel("Conns", Label("hi")) })
	h.want("╭ Conns ───╮", "│ hi       │", "╰──────────╯")
}

func TestButtonClickNeedsReleaseInside(t *testing.T) {
	clicks := 0
	h := newHarness(t, 20, 1, func() view.Element {
		return Row(NewButton("Go", func() { clicks++ }))
	})
	h.want(" Go")
	h.send(click(1, 0)...)
	mustErrIf(t, clicks != 1, "click: %d", clicks)
	h.send(press(1, 0), drag(10, 0), release(10, 0))
	h.send(press(1, 0), release(10, 0))
	mustErrIf(t, clicks != 1, "release outside fired: %d", clicks)
	h.send(key(input.KeyEnter), ch(' '))
	mustErrIf(t, clicks != 3, "keys: %d", clicks)
}

func TestButtonStylesFollowState(t *testing.T) {
	h := newHarness(t, 10, 1, func() view.Element { return Row(NewButton("Go", nil), NewButton("No", nil)) })
	if got := h.buf.At(0, 0).Style; got != Theme.Button {
		t.Fatalf("idle style %+v", got)
	}
	h.send(input.Mouse{X: 0, Y: 0, Action: input.MouseMove})
	if got := h.buf.At(0, 0).Style; got != Theme.ButtonHover {
		t.Fatalf("hover style %+v", got)
	}
	h.send(press(0, 0))
	if got := h.buf.At(0, 0).Style; got != Theme.ButtonPress {
		t.Fatalf("press style %+v", got)
	}
	h.send(release(0, 0), input.Mouse{X: 9, Y: 0, Action: input.MouseMove})
	if got := h.buf.At(0, 0).Style; got != Theme.ButtonFocus {
		t.Fatalf("focus style %+v", got)
	}
}

type field struct {
	value string
	mask  rune
}

func (f *field) element() view.Element {
	return view.E(Input{Value: f.value, OnChange: func(s string) { f.value = s }, AutoFocused: true, Mask: f.mask, Placeholder: "filter"})
}

func TestInputEditing(t *testing.T) {
	f := &field{}
	h := newHarness(t, 20, 1, f.element)
	h.want("filter")
	h.send(typed("hello world")...)
	h.want("hello world")
	if h.cur.X != 11 || !h.cur.Visible {
		t.Fatalf("cursor %+v", h.cur)
	}
	h.send(ctrl('w'))
	mustErrIf(t, f.value != "hello ", "ctrl+w: %q", f.value)
	h.send(key(input.KeyHome), ch('>'), key(input.KeyEnd), key(input.KeyBackspace))
	mustErrIf(t, f.value != ">hello", "home/end edit: %q", f.value)
	h.send(input.Key{Code: input.KeyLeft, Mods: input.ModCtrl}, key(input.KeyDelete))
	mustErrIf(t, f.value != "hello", "word left + delete: %q", f.value)
	h.send(input.Paste{Text: "a\nb"})
	mustErrIf(t, f.value != "a bhello", "paste: %q", f.value)
	h.send(ctrl('u'))
	mustErrIf(t, f.value != "hello", "ctrl+u: %q", f.value)
}

func TestInputClickPlacesCursorAndScrolls(t *testing.T) {
	f := &field{value: "0123456789abcdef"}
	h := newHarness(t, 8, 1, f.element)
	h.send(key(input.KeyEnd))
	h.want("9abcdef")
	if h.cur.X != 7 {
		t.Fatalf("cursor at end %+v", h.cur)
	}
	h.send(click(2, 0)...)
	h.send(ch('_'))
	mustErrIf(t, f.value != "0123456789a_bcdef", "insert at click: %q", f.value)
}

func TestInputWideCharactersAndMask(t *testing.T) {
	f := &field{}
	h := newHarness(t, 10, 1, f.element)
	h.send(typed("日本")...)
	if h.cur.X != 4 {
		t.Fatalf("cursor after wide %+v", h.cur)
	}
	h.send(key(input.KeyLeft), key(input.KeyBackspace))
	mustErrIf(t, f.value != "本", "backspace wide: %q", f.value)
	f.value, f.mask = "pass", '•'
	h.frame()
	h.want("••••")
}

type listModel struct {
	count    int
	selected int
	built    map[int]bool
	act      []int
}

func (m *listModel) element() view.Element {
	m.built = map[int]bool{}
	return view.E(List{
		Count: m.count, Selected: m.selected, AutoFocused: true,
		OnSelect:   func(i int) { m.selected = i },
		OnActivate: func(i int) { m.act = append(m.act, i) },
		Row: func(i int, _ bool) view.Element {
			m.built[i] = true
			return Label(fmt.Sprintf("row %d", i))
		},
	})
}

func TestListBuildsOnlyVisibleRows(t *testing.T) {
	m := &listModel{count: 1_000_000}
	h := newHarness(t, 12, 4, m.element)
	h.want("row 0      ┃", "row 1      │", "row 2      │", "row 3      │")
	mustErrIf(t, len(m.built) != 4, "built %d rows", len(m.built))
	h.send(key(input.KeyEnd))
	mustErrIf(t, m.selected != 999_999, "end: %d", m.selected)
	h.want("row 999996 │", "row 999997 │", "row 999998 │", "row 999999 ┃")
}

func TestListKeysScrollToSelection(t *testing.T) {
	m := &listModel{count: 10}
	h := newHarness(t, 10, 3, m.element)
	h.send(key(input.KeyDown), key(input.KeyDown), key(input.KeyDown))
	mustErrIf(t, m.selected != 3, "down: %d", m.selected)
	h.want("row 1    ┃", "row 2    │", "row 3    │")
	if got := h.buf.At(0, 2).Style; got.Bg != Theme.Selected.Bg {
		t.Fatalf("selected row style %+v", got)
	}
	h.send(ch('k'), key(input.KeyPageDown))
	mustErrIf(t, m.selected != 4, "k then pgdown: %d", m.selected)
	h.send(key(input.KeyEnter))
	mustErrIf(t, !slices.Equal(m.act, []int{4}), "activate: %v", m.act)
}

func TestListMouse(t *testing.T) {
	m := &listModel{count: 50}
	h := newHarness(t, 10, 5, m.element)
	h.send(click(2, 3)...)
	mustErrIf(t, m.selected != 3, "click: %d", m.selected)
	h.send(wheelDown(2, 2))
	h.want("row 3    ┃", "row 4    │", "row 5    │", "row 6    │", "row 7    │")
	mustErrIf(t, m.selected != 3, "wheel changed selection: %d", m.selected)
	h.tree.Dispatch(press(2, 1))
	h.tree.Dispatch(release(2, 1))
	h.tree.Dispatch(press(2, 1))
	h.tree.Dispatch(release(2, 1))
	mustErrIf(t, !slices.Equal(m.act, []int{4}) || m.selected != 4, "double click: act %v selected %d", m.act, m.selected)
}

func TestListScrollbarDrag(t *testing.T) {
	m := &listModel{count: 100}
	h := newHarness(t, 10, 10, m.element)
	h.send(press(9, 0), drag(9, 9), release(9, 9))
	h.want("row 90   │", "row 91   │", "row 92   │", "row 93   │", "row 94   │", "row 95   │", "row 96   │", "row 97   │", "row 98   │", "row 99   ┃")
	h.send(click(9, 0)...)
	if got := h.lines()[0]; got != "row 80   │" {
		t.Fatalf("track click: %q", got)
	}
}

func TestListKeepsRowStateByKey(t *testing.T) {
	items := []string{"a", "b", "c"}
	sel := 1
	h := newHarness(t, 6, 3, func() view.Element {
		return view.E(List{Count: len(items), Selected: sel, Key: func(i int) string { return items[i] }, Row: func(i int, _ bool) view.Element { return Label(items[i]) }})
	})
	before := h.tree.Root().Child(1)
	items = []string{"z", "a", "b", "c"}
	h.frame()
	if after := h.tree.Root().Child(2); after != before {
		t.Fatal("row node did not follow its key")
	}
}

type tableModel struct {
	rows     [][]string
	sortBy   int
	desc     bool
	selected int
}

func (m *tableModel) element() view.Element {
	return view.E(Table{
		Columns: []TableColumn{{Title: "Host"}, {Title: "Port", Align: layout.End}, {Title: "State", Width: layout.Grow(1)}},
		Count:   len(m.rows),
		Cell:    func(r, c int) Span { return Span{Text: m.rows[r][c]} },
		SortBy:  m.sortBy, SortDesc: m.desc, Selected: m.selected,
		OnSelect: func(i int) { m.selected = i },
		OnSort: func(c int) {
			if m.sortBy == c {
				m.desc = !m.desc
			}
			m.sortBy = c
			slices.SortStableFunc(m.rows, func(a, b []string) int {
				if m.desc {
					return strings.Compare(b[c], a[c])
				}
				return strings.Compare(a[c], b[c])
			})
		},
	})
}

func TestTableLaysOutColumnsAndSorts(t *testing.T) {
	m := &tableModel{rows: [][]string{{"b.example", "443", "ESTABLISHED"}, {"a.example", "80", "TIME_WAIT"}}, sortBy: -1}
	h := newHarness(t, 30, 3, m.element)
	h.want("Host        Port State", "b.example    443 ESTABLISHED", "a.example     80 TIME_WAIT")
	h.send(click(1, 0)...)
	h.want("Host ▲      Port State", "a.example     80 TIME_WAIT", "b.example    443 ESTABLISHED")
	h.send(click(1, 0)...)
	h.want("Host ▼      Port State", "b.example    443 ESTABLISHED", "a.example     80 TIME_WAIT")
	h.send(click(2, 2)...)
	mustErrIf(t, m.selected != 1, "row click: %d", m.selected)
}

func TestSplitDividerDrags(t *testing.T) {
	h := newHarness(t, 11, 1, func() view.Element { return SplitPanes(Horizontal, Label("left"), Label("right")) })
	h.want("left │right")
	h.send(press(5, 0), drag(7, 0), release(7, 0))
	h.want("left   │rig")
	if got := h.buf.At(7, 0).Style; got != Theme.DividerActive {
		t.Fatalf("hovered divider style %+v", got)
	}
	h.send(input.Mouse{X: 0, Y: 0, Action: input.MouseMove})
	if got := h.buf.At(7, 0).Style; got != Theme.Divider {
		t.Fatalf("divider style while a pane is hovered %+v", got)
	}
	h.buf = cell.NewBuffer(21, 1)
	h.frame()
	if got := h.lines()[0]; !strings.HasPrefix(got, "left") || strings.Index(got, "│") != 14 {
		t.Fatalf("after resize: %q", got)
	}
}

func TestModalTrapsFocusAndCloses(t *testing.T) {
	open := false
	clicked := ""
	h := newHarness(t, 20, 5, func() view.Element {
		return Layers(
			Column(NewButton("Under", func() { clicked = "under" })),
			view.If(open, view.E(Modal{OnClose: func() { open = false }}, Panel("Help", Row(NewButton("A", func() { clicked = "a" }), NewButton("B", func() { clicked = "b" }))))),
		)
	})
	h.send(key(input.KeyTab))
	open = true
	h.frame()
	if got := h.buf.At(0, 0).Style; got.Attrs&cell.Dim == 0 {
		t.Fatalf("backdrop not dimmed: %+v", got)
	}
	h.send(key(input.KeyTab), key(input.KeyEnter))
	mustErrIf(t, clicked != "b", "tab inside the modal, got %q", clicked)
	h.send(key(input.KeyTab), key(input.KeyEnter))
	mustErrIf(t, clicked != "a", "tab wraps inside the modal, got %q", clicked)
	h.send(click(0, 0)...)
	mustErrIf(t, open || clicked != "a", "backdrop click: open %v clicked %q", open, clicked)
	h.send(key(input.KeyEnter))
	mustErrIf(t, clicked != "under", "focus after close: %q", clicked)
	open = true
	h.frame()
	h.send(key(input.KeyEscape))
	mustErrIf(t, open, "escape did not close")
	open = true
	h.frame()
	for _, r := range "cz" {
		mustErrIf(t, h.tree.Dispatch(ctrl(r)), "modal consumed ctrl+%c, so the app cannot quit or suspend", r)
	}
	mustErrIf(t, h.tree.Dispatch(ctrl('a')) == false, "modal let ctrl+a reach what is under it")
}

func TestScrollWheelAndFollowEnd(t *testing.T) {
	n := 3
	h := newHarness(t, 6, 3, func() view.Element {
		var rows []view.Element
		for i := range n {
			rows = append(rows, Label(fmt.Sprintf("l%d", i)))
		}
		return view.E(Scroll{FollowEnd: true}, Column(rows...))
	})
	h.want("l0", "l1", "l2")
	n = 6
	h.frame()
	h.want("l3   │", "l4   │", "l5   ┃")
	h.send(input.Mouse{X: 0, Y: 0, Button: input.ButtonWheelUp, Action: input.MousePress})
	h.want("l0   ┃", "l1   │", "l2   │")
	n = 8
	h.frame()
	h.want("l0   ┃", "l1   │", "l2   │")
}

func TestTextAreaEditing(t *testing.T) {
	value := ""
	h := newHarness(t, 10, 3, func() view.Element {
		return view.E(TextArea{Value: value, OnChange: func(s string) { value = s }, AutoFocused: true})
	})
	h.send(typed("abcdef")...)
	h.send(key(input.KeyEnter))
	h.send(typed("xy")...)
	h.want("abcdef", "xy")
	h.send(key(input.KeyUp))
	if h.cur.X != 2 || h.cur.Y != 0 {
		t.Fatalf("up keeps column: %+v", h.cur)
	}
	h.send(key(input.KeyEnd), key(input.KeyDown))
	if h.cur.X != 2 || h.cur.Y != 1 {
		t.Fatalf("down clamps column: %+v", h.cur)
	}
	h.send(key(input.KeyHome), key(input.KeyBackspace))
	mustErrIf(t, value != "abcdefxy", "backspace joins lines: %q", value)
	h.send(input.Paste{Text: "1\r\n2"})
	h.want("abcdef1", "2xy")
}

func TestTextAreaBoundaryVerticalArrows(t *testing.T) {
	value := "first\nsecond line"
	h := newHarness(t, 20, 4, func() view.Element {
		return view.E(TextArea{Value: value, OnChange: func(s string) { value = s }, AutoFocused: true})
	})
	h.frame()
	h.send(key(input.KeyHome))
	h.send(key(input.KeyDown))
	if h.cur.X != 0 || h.cur.Y != 1 {
		t.Fatalf("first down moves to last line start: %+v", h.cur)
	}
	h.send(key(input.KeyDown))
	if h.cur.X != len("second line") || h.cur.Y != 1 {
		t.Fatalf("down on last line moves to end of line: %+v", h.cur)
	}
	h.send(key(input.KeyUp))
	if h.cur.X != len("first") || h.cur.Y != 0 {
		t.Fatalf("up moves to first line: %+v", h.cur)
	}
	h.send(key(input.KeyUp))
	if h.cur.X != 0 || h.cur.Y != 0 {
		t.Fatalf("up on first line moves to start of line: %+v", h.cur)
	}
}

func TestSparkline(t *testing.T) {
	h := newHarness(t, 6, 1, func() view.Element {
		return view.E(Sparkline{Values: []float64{0, 1, 2, 4, 8}})
	})
	h.want("  ▁▂▄█")
	h = newHarness(t, 2, 2, func() view.Element {
		return Fixed(2, view.E(Sparkline{Values: []float64{1, 2}}))
	})
	h.want(" █", "██")
}

func TestTabBar(t *testing.T) {
	active := 0
	h := newHarness(t, 30, 2, func() view.Element {
		return Tabs([]string{"Conns", "Stats"}, active, func(i int) { active = i }, Label(fmt.Sprintf("tab %d", active)))
	})
	h.want(" Conns   Stats", "tab 0")
	h.send(click(9, 0)...)
	h.want(" Conns   Stats", "tab 1")
	h.send(key(input.KeyLeft))
	mustErrIf(t, active != 0, "left: %d", active)
}

func TestOnKeyCatchesUnusedKeys(t *testing.T) {
	var got []string
	f := &field{}
	h := newHarness(t, 10, 1, func() view.Element {
		return OnKey(func(k input.Key) bool {
			got = append(got, k.String())
			return true
		}, f.element())
	})
	h.send(ch('q'), key(input.KeyF1))
	mustErrIf(t, f.value != "q" || !slices.Equal(got, []string{"f1"}), "value %q, handler saw %v", f.value, got)
}

func TestNestedFlexSharesItsFinalSize(t *testing.T) {
	// Auto measures the inner column in all ten rows, then gives it five.
	hs := newHarness(t, 4, 10, func() view.Element {
		inner := view.E(Flex{Dir: Vertical}, Percent(50, view.E(Box{Style: cell.Style{Bg: cell.RGB(1, 2, 3)}}, Label("a"))))
		return view.E(Flex{Dir: Vertical}, inner, Label("b"))
	})
	filled := 0
	for y := range 10 {
		if hs.buf.At(0, y).Style.Bg == cell.RGB(1, 2, 3) {
			filled++
		}
	}
	mustErrLogIf(t, filled != 2, "half of a 5 row column filled %d rows, want 2", filled)
}

func TestNestedFlexTakesItsContentSize(t *testing.T) {
	h := newHarness(t, 12, 5, func() view.Element {
		return Column(Label("top"), Row(NewButton("Add", nil)), view.E(Input{Placeholder: "type"}))
	})
	h.want("top", " Add", "type")
}

func TestButtonVariants(t *testing.T) {
	h := newHarness(t, 24, 1, func() view.Element {
		return Row(view.E(Button{Label: "D"}), view.E(Button{Label: "P", Variant: ButtonPrimary}),
			view.E(Button{Label: "X", Variant: ButtonDanger}), view.E(Button{Label: "Off", Variant: ButtonDanger, Disabled: true}),
			view.E(Button{Label: "Own", Variant: ButtonPrimary, Style: Theme.Accent}))
	})
	h.want(" D  P  X  Off  Own")
	for _, check := range []struct {
		x     int
		style cell.Style
	}{{0, Theme.Button}, {3, Theme.ButtonPrimary}, {6, Theme.ButtonDanger}, {9, Theme.Muted}, {14, Theme.Accent}} {
		if got := h.buf.At(check.x, 0).Style; got != check.style {
			t.Fatalf("style at %d: %+v, want %+v", check.x, got, check.style)
		}
	}
	h.send(input.Mouse{X: 6, Y: 0, Action: input.MouseMove})
	if got := h.buf.At(6, 0).Style; got != Theme.ButtonHover {
		t.Fatalf("variant hover: %+v", got)
	}
	h.send(press(6, 0))
	if got := h.buf.At(6, 0).Style; got != Theme.ButtonPress {
		t.Fatalf("variant press: %+v", got)
	}
	h.send(release(6, 0), input.Mouse{X: 23, Y: 0, Action: input.MouseMove})
	if got := h.buf.At(6, 0).Style; got != Theme.ButtonFocus {
		t.Fatalf("variant focus: %+v", got)
	}
}

func TestButtonAutoFocused(t *testing.T) {
	clicked := false
	h := newHarness(t, 15, 1, func() view.Element {
		return Row(NewButton("First", nil), view.E(Button{Label: "Auto", AutoFocused: true, OnClick: func() { clicked = true }}))
	})
	h.want(" First  Auto")
	if got := h.tree.Focused(); got == nil || got.Widget().(Button).Label != "Auto" {
		t.Fatal("AutoFocused button did not take focus")
	}
	h.send(key(input.KeyEnter))
	mustErrIf(t, !clicked, "autofocused button did not activate")
}

func TestDialogRendersAndNavigates(t *testing.T) {
	open := false
	clicked, underneath := "", 0
	h := newHarness(t, 40, 9, func() view.Element {
		return OnKey(func(k input.Key) bool {
			if k.Code == input.KeyTab {
				return false
			}
			underneath++
			return true
		}, Layers(
			NewButton("Under", func() { clicked = "under" }),
			view.If(open, (Dialog{Title: "Update", Text: "Proceed with update?", Width: 30,
				OnClose: func() { open = false }, Buttons: []DialogButton{
					{Label: "Cancel", OnClick: func() { clicked = "cancel" }},
					{Label: "Save", Variant: ButtonPrimary, Default: true, OnClick: func() { clicked = "save" }},
				}}).Element()),
		))
	})
	h.send(key(input.KeyTab))
	previous := h.tree.Focused()
	open = true
	h.frame()
	h.want(" Under", "", "        ╭ Update ──────────────╮", "        │ Proceed with update? │",
		"        │                      │", "        │       Cancel   Save  │", "        ╰──────────────────────╯")
	focused := func(want string) {
		t.Helper()
		if got := h.tree.Focused(); got == nil || got.Widget().(Button).Label != want {
			t.Fatalf("focus is not on %s", want)
		}
	}
	focused("Save")
	h.send(key(input.KeyEnter))
	mustErrIf(t, clicked != "save", "default action: %q", clicked)
	h.send(key(input.KeyRight))
	focused("Cancel")
	h.send(key(input.KeyEnter))
	mustErrIf(t, clicked != "cancel", "right action: %q", clicked)
	h.send(key(input.KeyLeft))
	focused("Save")
	h.send(key(input.KeyTab))
	focused("Cancel")
	h.send(ch('q'), key(input.KeyF1))
	mustErrIf(t, underneath != 0, "keys escaped the dialog: %d", underneath)
	h.send(key(input.KeyEscape))
	mustErrIf(t, open || h.tree.Focused() != previous, "escape did not close and restore focus")
	h.send(key(input.KeyEnter))
	mustErrIf(t, clicked != "under", "restored action: %q", clicked)
	open = true
	h.frame()
	h.send(click(0, 8)...)
	mustErrIf(t, open || h.tree.Focused() != previous, "backdrop did not close and restore focus")
}

func TestDialogBodyWidthAndFirstAction(t *testing.T) {
	h := newHarness(t, 70, 9, func() view.Element {
		return Layers((Dialog{Title: "Body", Text: "ignored", Body: Paragraph(strings.Repeat("x", 80)),
			BorderStyle: Theme.NoticeError, Buttons: []DialogButton{{Label: "First"}, {Label: "Second"}}}).Element())
	})
	if got := h.tree.Focused(); got == nil || got.Widget().(Button).Label != "First" {
		t.Fatal("first action did not take focus")
	}
	lines := h.lines()
	if lines[2] != "     │ "+strings.Repeat("x", 56)+" │" || lines[3] != "     │ "+strings.Repeat("x", 24)+strings.Repeat(" ", 32)+" │" {
		t.Fatalf("body or default width:\n%s", strings.Join(lines, "\n"))
	}
	if got := h.buf.At(5, 1).Style; got != Theme.NoticeError {
		t.Fatalf("border style: %+v", got)
	}
	h.root = func() view.Element {
		return Layers((Dialog{Body: view.E(Input{AutoFocused: true}), Buttons: []DialogButton{{Label: "Action"}}}).Element())
	}
	h.tree = view.NewTree(uni.Graphemes)
	h.frame()
	if got := h.tree.Focused(); got == nil {
		t.Fatal("body dialog has no focus")
	} else if b, ok := got.Widget().(Button); !ok || b.Label != "Action" {
		t.Fatal("body autofocus overrode the first action")
	}
	closed := false
	h.root = func() view.Element {
		return Layers((Dialog{Text: "Only body", OnClose: func() { closed = true }}).Element())
	}
	h.frame()
	h.send(key(input.KeyEscape))
	mustErrIf(t, !closed, "dialog without actions did not close")
}

func TestConfirmCallbacks(t *testing.T) {
	confirmed, cancelled := 0, 0
	h := newHarness(t, 32, 7, func() view.Element {
		return Layers(Confirm("Confirm", "Apply changes?", "Apply", func() { confirmed++ }, func() { cancelled++ }).Element())
	})
	if !strings.Contains(strings.Join(h.lines(), "\n"), "Cancel   Apply") {
		t.Fatalf("confirm actions: %v", h.lines())
	}
	h.send(key(input.KeyEnter), key(input.KeyLeft), key(input.KeyEnter), key(input.KeyEscape))
	mustErrIf(t, confirmed != 1 || cancelled != 2, "confirm %d cancel %d", confirmed, cancelled)
	button := h.tree.Find(func(n *view.Node) bool {
		b, ok := n.Widget().(Button)
		return ok && b.Label == "Apply"
	})
	mustErrIf(t, button == nil || button.Widget().(Button).Variant != ButtonPrimary, "confirm action is not primary")
}

func TestDialogArrowDirection(t *testing.T) {
	h := newHarness(t, 28, 7, func() view.Element {
		return Layers((Dialog{Text: "Choose", Buttons: []DialogButton{{Label: "A"}, {Label: "B", Default: true}, {Label: "C"}}}).Element())
	})
	if !strings.Contains(strings.Join(h.lines(), "\n"), " A   B   C ") {
		t.Fatalf("action row: %v", h.lines())
	}
	for _, step := range []struct {
		key  input.KeyCode
		want string
	}{{input.KeyRight, "C"}, {input.KeyLeft, "B"}, {input.KeyLeft, "A"}, {input.KeyLeft, "C"}, {input.KeyRight, "A"}} {
		h.send(key(step.key))
		if got := h.tree.Focused(); got == nil || got.Widget().(Button).Label != step.want {
			t.Fatalf("after %v focus is not %s", step.key, step.want)
		}
	}
}

func TestNotificationsStackTopRight(t *testing.T) {
	var notices Notifications
	notices.Push(NoticeInfo, "One", "first")
	notices.Push(NoticeSuccess, "Two", "second")
	notices.Push(NoticeWarning, "Three", "third")
	h := newHarness(t, 46, 12, func() view.Element { return Layers(Label("under"), notices.Element()) })
	h.want("under",
		"     ╭ i One ───────────────────────────────╮", "     │ first                                │", "     ╰──────────────────────────────────────╯",
		"     ╭ ✓ Two ───────────────────────────────╮", "     │ second                               │", "     ╰──────────────────────────────────────╯",
		"     ╭ ! Three ─────────────────────────────╮", "     │ third                                │", "     ╰──────────────────────────────────────╯")
	mustErrIf(t, h.tree.Focused() != nil, "notifications took focus")
}

func TestNotificationsMaxAndItems(t *testing.T) {
	notices := Notifications{Max: 2}
	first := notices.Push(NoticeInfo, "One", "first")
	second := notices.Push(NoticeInfo, "Two", "second")
	third := notices.Push(NoticeInfo, "Three", "third")
	if notices.Len() != 2 || !slices.Equal(notices.Items(), []Notice{{second, NoticeInfo, "Two", "second"}, {third, NoticeInfo, "Three", "third"}}) {
		t.Fatalf("bounded items: %v", notices.Items())
	}
	copy := notices.Items()
	copy[0].Title = "changed"
	mustErrIf(t, notices.Items()[0].Title != "Two", "Items exposed internal storage")
	h := newHarness(t, 44, 9, func() view.Element { return Layers(notices.Element()) })
	if screen := strings.Join(h.lines(), "\n"); strings.Contains(screen, "One") || !strings.Contains(screen, "Two") || !strings.Contains(screen, "Three") {
		t.Fatalf("bounded screen: %s", screen)
	}
	notices.Dismiss(first)
	notices.Dismiss(second)
	if notices.Len() != 1 || notices.Items()[0].ID != third {
		t.Fatalf("dismiss: %v", notices.Items())
	}
	notices.Clear()
	h.frame()
	h.want()
	mustErrIf(t, notices.Len() != 0 || notices.Push(NoticeError, "Next", "") <= third, "Clear did not empty notices and preserve ID sequence")
	var defaults Notifications
	for range 6 {
		defaults.Push(NoticeInfo, "", "")
	}
	if defaults.Len() != 5 || defaults.Items()[0].ID != 2 {
		t.Fatalf("default Max: %v", defaults.Items())
	}
}

func TestNotificationsDismissAndKeepFocus(t *testing.T) {
	var notices Notifications
	first := notices.Push(NoticeInfo, "One", "first")
	second := notices.Push(NoticeInfo, "Two", "second")
	third := notices.Push(NoticeInfo, "Three", "third")
	f := &field{}
	h := newHarness(t, 50, 12, func() view.Element { return Layers(f.element(), notices.Element()) })
	focused := h.tree.Focused()
	h.send(ch('a'))
	h.send(input.Mouse{X: 10, Y: 5, Action: input.MouseMove})
	retained := h.tree.Find(func(n *view.Node) bool { return n.Key() == fmt.Sprint(second) })
	mustErrIf(t, retained == nil || !retained.Hovered(), "second toast not hovered")
	notices.Dismiss(first)
	h.frame()
	if got := h.tree.Find(func(n *view.Node) bool { return n.Key() == fmt.Sprint(second) }); got != retained || !got.Hovered() || got.Rect().Y != 1 {
		t.Fatal("toast lost its keyed node or hover state")
	}
	h.send(click(10, 2)...)
	if notices.Len() != 1 || notices.Items()[0].ID != third {
		t.Fatalf("click dismissed wrong notices: %v", notices.Items())
	}
	h.send(ch('b'))
	mustErrIf(t, f.value != "ab" || h.tree.Focused() != focused || !h.cur.Visible, "toast stole focus or keys: %q", f.value)
	if got := h.lines()[0]; got != "ab" {
		t.Fatalf("input screen: %q", got)
	}
}

func TestNotificationsClicksPassThroughOutside(t *testing.T) {
	var notices Notifications
	notices.Push(NoticeInfo, "Toast", "message")
	clicks := 0
	h := newHarness(t, 50, 8, func() view.Element {
		return Layers(Fill(OnClick(func(*view.PointerEvent) { clicks++ }, Label("under"))), notices.Element())
	})
	for _, p := range []layout.Point{{X: 0, Y: 2}, {X: 10, Y: 0}, {X: 49, Y: 2}, {X: 10, Y: 4}} {
		h.send(click(p.X, p.Y)...)
	}
	if clicks != 4 || notices.Len() != 1 {
		t.Fatalf("outside clicks: under %d notices %d", clicks, notices.Len())
	}
	h.send(click(10, 2)...)
	if clicks != 4 || notices.Len() != 0 {
		t.Fatalf("toast click: under %d notices %d", clicks, notices.Len())
	}
	h.want("under")
}

func TestNotificationsWrapAt40(t *testing.T) {
	var notices Notifications
	notices.Push(NoticeError, "Wide", strings.Repeat("x", 50))
	h := newHarness(t, 50, 8, func() view.Element { return Layers(notices.Element()) })
	h.want("", "         ╭ ✗ Wide ──────────────────────────────╮",
		"         │ "+strings.Repeat("x", 36)+" │", "         │ "+strings.Repeat("x", 14)+strings.Repeat(" ", 22)+" │",
		"         ╰──────────────────────────────────────╯")
	h.buf = cell.NewBuffer(14, 10)
	h.frame()
	if got := h.lines()[2]; got != " │ xxxxxxxx │" {
		t.Fatalf("narrow toast: %q", got)
	}
}

func TestNoticeLevelStylesAndGlyphs(t *testing.T) {
	for _, tc := range []struct {
		level NoticeLevel
		style cell.Style
	}{{NoticeInfo, Theme.NoticeInfo}, {NoticeSuccess, Theme.NoticeSuccess}, {NoticeWarning, Theme.NoticeWarning}, {NoticeError, Theme.NoticeError}} {
		t.Run(fmt.Sprint(tc.level), func(t *testing.T) {
			var notices Notifications
			notices.Push(tc.level, "Title", "body")
			h := newHarness(t, 44, 6, func() view.Element { return Layers(notices.Element()) })
			glyph, _ := tc.level.appearance()
			for _, method := range []uni.Method{uni.Codepoints, uni.Graphemes} {
				mustErrIf(t, method.Width(glyph) != 1, "glyph %q is not one column with %s", glyph, method)
			}
			if got := h.buf.At(3, 1).Style; got != tc.style {
				t.Fatalf("notice border style: %+v", got)
			}
			if got := h.buf.At(5, 1).Style; got != merge(tc.style, Theme.Title) || h.buf.At(5, 1).Text != glyph {
				t.Fatalf("notice title glyph or style: %+v", got)
			}
		})
	}
}

func TestDialogAndNotificationsClearTheirSurfaces(t *testing.T) {
	for _, kind := range []string{"dialog", "notification"} {
		t.Run(kind, func(t *testing.T) {
			var notices Notifications
			notices.Push(NoticeInfo, "Toast", "body")
			h := newHarness(t, 50, 10, func() view.Element {
				overlay := notices.Element()
				if kind == "dialog" {
					overlay = (Dialog{Text: "body", Buttons: []DialogButton{{Label: "OK"}}}).Element()
				}
				return Layers(Fill(Paragraph(strings.Repeat("u", 500))), overlay)
			})
			box := h.tree.Find(func(n *view.Node) bool { _, ok := n.Widget().(SurfaceBox); return ok })
			mustErrIf(t, box == nil, "overlay has no surface")
			r := box.Rect()
			want := strings.Repeat("u", r.X) + "│ body" + strings.Repeat(" ", r.W-7) + "│" + strings.Repeat("u", 50-r.X-r.W)
			if got := h.lines()[r.Y+1]; got != want {
				t.Fatalf("surface body row: %q, want %q", got, want)
			}
			if kind == "dialog" {
				want = strings.Repeat("u", r.X) + "│" + strings.Repeat(" ", r.W-2) + "│" + strings.Repeat("u", 50-r.X-r.W)
				if got := h.lines()[r.Y+2]; got != want {
					t.Fatalf("dialog blank row: %q, want %q", got, want)
				}
			}
		})
	}
}

func knownImage() *cell.Image {
	pixels := image.NewNRGBA(image.Rect(0, 0, 2, 4))
	colors := []color.NRGBA{{R: 255, A: 255}, {G: 255, A: 255}, {B: 255, A: 255}, {R: 255, G: 255, A: 255}, {R: 255, B: 255, A: 255}, {G: 255, B: 255, A: 255}, {R: 255, G: 255, B: 255, A: 255}, {A: 255}}
	for index, shade := range colors {
		pixels.SetNRGBA(index%2, index/2, shade)
	}
	return cell.NewImage(pixels)
}

func TestImageHalfBlockColors(t *testing.T) {
	source := knownImage()
	tree := view.NewTree(uni.Graphemes)
	tree.CellWidth, tree.CellHeight = 1, 2
	buffer := cell.NewBuffer(2, 2)
	cursor := tree.Frame(view.E(Image{Source: source}), buffer)
	mustErrIf(t, len(buffer.Images()) != 0, "fallback recorded protocol placements")
	for row := 0; row < 2; row++ {
		for col := 0; col < 2; col++ {
			actual := buffer.At(col, row)
			topRed, topGreen, topBlue, _ := source.Pixels.At(col, row*2).RGBA()
			bottomRed, bottomGreen, bottomBlue, _ := source.Pixels.At(col, row*2+1).RGBA()
			wanted := cell.Cell{Text: "▀", Width: 1, Style: cell.Style{Fg: cell.RGB(uint8(topRed>>8), uint8(topGreen>>8), uint8(topBlue>>8)), Bg: cell.RGB(uint8(bottomRed>>8), uint8(bottomGreen>>8), uint8(bottomBlue>>8))}}
			mustErrIf(t, actual != wanted, "cell %d,%d got %+v want %+v", col, row, actual, wanted)
		}
	}
	for _, mode := range []cell.ColorMode{cell.ColorTrue, cell.Color256, cell.Color16} {
		renderer := cell.NewRenderer(2, 2, cell.Options{Colors: mode})
		screen := vt.New(2, 2)
		screen.Autowrap = false
		screen.Write(renderer.Render(buffer, cursor))
		if len(screen.Errors) != 0 {
			t.Fatal(screen.Errors)
		}
		for row := 0; row < 2; row++ {
			for col := 0; col < 2; col++ {
				wanted := buffer.At(col, row)
				wanted.Style.Fg = wanted.Style.Fg.Downgrade(mode)
				wanted.Style.Bg = wanted.Style.Bg.Downgrade(mode)
				if screen.Cell(col, row) != wanted {
					t.Fatalf("mode %v cell %+v want %+v", mode, screen.Cell(col, row), wanted)
				}
			}
		}
	}
}

func TestImageFitModes(t *testing.T) {
	source := cell.NewImage(image.NewNRGBA(image.Rect(0, 0, 100, 100)))
	for _, test := range []struct {
		name string
		mode FitMode
		rect layout.Rect
		crop image.Rectangle
	}{
		{"contain", Contain, layout.Rect{X: 2, W: 5, H: 5}, image.Rect(0, 0, 100, 100)},
		{"cover", Cover, layout.Rect{W: 10, H: 5}, image.Rect(0, 25, 100, 75)},
		{"stretch", Stretch, layout.Rect{W: 10, H: 5}, image.Rect(0, 0, 100, 100)},
		{"none", None, layout.Rect{W: 10, H: 10}, image.Rect(0, 0, 100, 100)},
	} {
		t.Run(test.name, func(t *testing.T) {
			widget := Image{Source: source, Fit: test.mode, Align: layout.Center}
			rect, crop := widget.geometry(layout.Size{W: 10, H: 5}, 10, 10)
			mustErrIf(t, rect != test.rect || crop != test.crop, "geometry %v %v want %v %v", rect, crop, test.rect, test.crop)
			tree := view.NewTree(uni.Graphemes)
			tree.Images = cell.ImageKitty
			tree.CellWidth, tree.CellHeight = 10, 10
			buffer := cell.NewBuffer(10, 5)
			tree.Frame(view.E(widget), buffer)
			if len(buffer.Images()) != 1 {
				t.Fatalf("placements %v", buffer.Images())
			}
			placement := buffer.Images()[0]
			mustErrIf(t, placement.Rect != image.Rect(rect.X, rect.Y, rect.X+min(rect.W, 10), rect.Y+min(rect.H, 5)), "placement %+v", placement)
			mustErrIf(t, test.mode == Stretch && placement.Image.Pixels.Bounds() != image.Rect(0, 0, 100, 50), "kitty stretch did not resample")
		})
	}
}

type imageLayoutParent struct{ constraints layout.Constraints }

func (parent imageLayoutParent) Layout(node *view.Node, constraints layout.Constraints) layout.Size {
	node.LayoutChild(0, parent.constraints)
	node.Place(0, layout.Point{})
	return constraints.Max()
}

func (imageLayoutParent) Draw(*view.Node, *view.Canvas) {}

func TestImageLayoutAndAspect(t *testing.T) {
	for _, mode := range []FitMode{Contain, Cover, Stretch, None} {
		for _, test := range []struct {
			name          string
			width, height int
			limit, want   layout.Size
		}{
			{"intrinsic", 0, 0, layout.Size{W: 30, H: 30}, layout.Size{W: 10, H: 5}},
			{"constrained", 0, 0, layout.Size{W: 4, H: 30}, layout.Size{W: 4, H: 2}},
			{"width", 6, 0, layout.Size{W: 30, H: 30}, layout.Size{W: 6, H: 3}},
			{"height", 0, 3, layout.Size{W: 30, H: 30}, layout.Size{W: 6, H: 3}},
			{"both", 8, 8, layout.Size{W: 30, H: 30}, layout.Size{W: 8, H: 8}},
		} {
			t.Run(test.name+string(rune('0'+mode)), func(t *testing.T) {
				tree := view.NewTree(uni.Graphemes)
				source := cell.NewImage(image.NewNRGBA(image.Rect(0, 0, 100, 100)))
				tree.Frame(view.E(imageLayoutParent{layout.Loose(test.limit)}, view.E(Image{Source: source, Fit: mode, Width: test.width, Height: test.height})), cell.NewBuffer(30, 30))
				if size := tree.Root().Child(0).Size(); size != test.want {
					t.Fatalf("size %v want %v", size, test.want)
				}
			})
		}
	}
	widget := Image{Source: cell.NewImage(image.NewNRGBA(image.Rect(0, 0, 100, 100))), Align: layout.Center}
	rect, _ := widget.geometry(layout.Size{W: 20, H: 10}, 10, 20)
	mustErrIf(t, rect != (layout.Rect{X: 0, W: 20, H: 10}), "non-square cell aspect %v", rect)
}

func TestImageScrollClip(t *testing.T) {
	for _, protocol := range []cell.ImageProtocol{cell.ImageNone, cell.ImageKitty, cell.ImageSixel, cell.ImageITerm} {
		t.Run(protocol.String(), func(t *testing.T) {
			tree := view.NewTree(uni.Graphemes)
			tree.Images = protocol
			tree.CellWidth, tree.CellHeight = 1, 2
			buffer := cell.NewBuffer(4, 2)
			source := cell.NewImage(image.NewNRGBA(image.Rect(0, 0, 4, 16)))
			root := view.E(Scroll{NoBar: true}, view.E(Image{Source: source, Width: 4, Height: 8, Fit: Stretch}))
			tree.Frame(root, buffer)
			mustErrIf(t, !tree.Dispatch(input.Mouse{X: 1, Y: 0, Button: input.ButtonWheelDown}), "scroll did not handle wheel")
			tree.Frame(root, buffer)
			if protocol == cell.ImageNone {
				mustErrIf(t, buffer.At(0, 0).Text != "▀" || len(buffer.Images()) != 0, "fallback did not scroll")
			} else {
				if len(buffer.Images()) != 1 {
					t.Fatal(buffer.Images())
				}
				placement := buffer.Images()[0]
				mustErrIf(t, placement.Rect != image.Rect(0, 0, 4, 2) || placement.Crop != image.Rect(0, 6, 4, 10), "scroll crop %+v", placement)
				renderer := cell.NewRenderer(4, 2, cell.Options{Images: protocol, CellWidth: 1, CellHeight: 2})
				screen := vt.New(4, 2)
				screen.Autowrap = false
				screen.CellWidth, screen.CellHeight = 1, 2
				screen.Write(renderer.Render(buffer, cell.Cursor{}))
				mustErrIf(t, len(screen.Errors) != 0 || len(screen.Placements) != 1 || screen.Placements[0].Rect != placement.Rect, "VT %+v errors %v", screen.Placements, screen.Errors)
			}
		})
	}
}

func TestImageAltAndCachedRaster(t *testing.T) {
	tree := view.NewTree(uni.Graphemes)
	buffer := cell.NewBuffer(6, 2)
	tree.Frame(view.E(Image{Alt: "absent"}), buffer)
	mustErrIf(t, buffer.At(0, 0).Text != "a", "missing alt")
	tree.Frame(view.E(imageLayoutParent{layout.Loose(layout.Size{W: 6, H: 2})}, view.E(Image{Alt: "absent"})), buffer)
	mustErrIf(t, tree.Root().Child(0).Size() != (layout.Size{W: 6, H: 1}) || buffer.At(0, 0).Text != "a", "alt text collapsed under loose constraints")
	source := knownImage()
	tree.CellWidth, tree.CellHeight = 1, 2
	root := view.E(Image{Source: source})
	tree.Frame(root, buffer)
	state := tree.Root().State().(*imageState)
	previous, version := state.raster, state.raster.Version
	tree.Frame(root, buffer)
	mustErrIf(t, state.raster != previous || state.raster.Version != version, "steady raster was rebuilt")
	source.SetPixels(knownImage().Pixels)
	tree.Frame(root, buffer)
	mustErrIf(t, state.raster.Version == version, "version did not invalidate raster")
}

func TestImageDecodeFormats(t *testing.T) {
	pixels := knownImage().Pixels
	for _, format := range []string{"png", "jpeg", "gif", "bmp", "webp"} {
		t.Run(format, func(t *testing.T) {
			var encoded bytes.Buffer
			var err error
			wanted := pixels.Bounds()
			switch format {
			case "png":
				err = png.Encode(&encoded, pixels)
			case "jpeg":
				err = jpeg.Encode(&encoded, pixels, nil)
			case "gif":
				err = gif.Encode(&encoded, pixels, nil)
			case "bmp":
				err = bmp.Encode(&encoded, pixels)
			case "webp":
				fixture, decodeErr := base64.StdEncoding.DecodeString("UklGRhwAAABXRUJQVlA4TA8AAAAvAAAAAAcQ/Y/+ByKi/wEA")
				err = decodeErr
				encoded.Write(fixture)
				wanted = image.Rect(0, 0, 1, 1)
			}
			mustErr(t, err)
			decoded, err := DecodeImage(bytes.NewReader(encoded.Bytes()))
			mustErrIf(t, err != nil || decoded.Pixels.Bounds() != wanted, "decode %v error %v", decoded, err)
			path := filepath.Join(t.TempDir(), "tiny."+format)
			mustErr(t, os.WriteFile(path, encoded.Bytes(), 0600))
			loaded, err := LoadImage(path)
			mustErrIf(t, err != nil || loaded.Pixels.Bounds() != wanted, "load %v error %v", loaded, err)
		})
	}
	if _, err := DecodeImage(bytes.NewBufferString("not an image")); err == nil {
		t.Fatal("invalid image accepted")
	}
	if _, err := LoadImage(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("missing file accepted")
	}
}

func TestPasteNormalization(t *testing.T) {
	for _, test := range []struct{ name, raw, single, multi string }{
		{"line endings", "a\r\nb\rc\nd\n", "a b c d", "a\nb\nc\nd\n"},
		{"tabs", "a\tb\t", "a b ", "a\tb\t"},
		{"controls", "a\x00\x01\x08\x0b\x0c\x1b\x7f\u0085b", "ab", "ab"},
		{"unicode", "é👩\u200d💻\t世界\r\n", "é👩\u200d💻 世界", "é👩\u200d💻\t世界\n"},
		{"empty lines", "a\n\nb\n\n", "a  b ", "a\n\nb\n\n"},
		{"newline", "\r\n", "", "\n"},
		{"empty", "", "", ""},
	} {
		for _, multiline := range []bool{false, true} {
			name, expected := "Input/", test.single
			if multiline {
				name, expected = "TextArea/", test.multi
			}
			t.Run(name+test.name, func(t *testing.T) {
				value := ""
				h := newHarness(t, 30, 3, func() view.Element {
					change := func(text string) { value = text }
					if multiline {
						return view.E(TextArea{Value: value, OnChange: change})
					}
					return view.E(Input{Value: value, OnChange: change})
				})
				h.send(input.Paste{Text: test.raw})
				mustErrIf(t, value != expected, "paste = %q, want %q", value, expected)
			})
		}
	}
}

func TestPasteAtCaret(t *testing.T) {
	for _, multiline := range []bool{false, true} {
		t.Run(map[bool]string{false: "Input", true: "TextArea"}[multiline], func(t *testing.T) {
			value := "aéb"
			h := newHarness(t, 10, 2, func() view.Element {
				change := func(text string) { value = text }
				if multiline {
					return view.E(TextArea{Value: value, OnChange: change})
				}
				return view.E(Input{Value: value, OnChange: change})
			})
			h.send(key(input.KeyRight), input.Paste{Text: "中"})
			mustErrIf(t, value != "a中éb", "paste at caret = %q", value)
		})
	}
}

func TestInputPasteReplacesSelection(t *testing.T) {
	for _, backwards := range []bool{false, true} {
		value := "aé中z"
		h := newHarness(t, 20, 1, func() view.Element {
			return view.E(Input{Value: value, MaxLength: 4, OnChange: func(text string) { value = text }})
		})
		if backwards {
			h.send(key(input.KeyEnd), key(input.KeyLeft))
		} else {
			h.send(key(input.KeyRight))
		}
		code := input.KeyRight
		if backwards {
			code = input.KeyLeft
		}
		h.send(input.Key{Code: code, Mods: input.ModShift}, input.Key{Code: code, Mods: input.ModShift}, input.Paste{Text: "猫犬鳥"})
		mustErrIf(t, value != "a猫犬z", "selection (backwards=%v) = %q", backwards, value)
	}
}

func TestInputMouseSelectionPaste(t *testing.T) {
	value := "abcdef"
	h := newHarness(t, 20, 1, func() view.Element {
		return view.E(Input{Value: value, OnChange: func(text string) { value = text }})
	})
	h.send(press(1, 0), drag(4, 0), release(4, 0), input.Paste{Text: "X"})
	mustErrIf(t, value != "aXef", "mouse selection paste = %q", value)
}

func TestTextMaxLength(t *testing.T) {
	for _, multiline := range []bool{false, true} {
		t.Run(map[bool]string{false: "Input", true: "TextArea"}[multiline], func(t *testing.T) {
			value, limit := "", 3
			h := newHarness(t, 20, 3, func() view.Element {
				change := func(text string) { value = text }
				if multiline {
					return view.E(TextArea{Value: value, MaxLength: limit, OnChange: change})
				}
				return view.E(Input{Value: value, MaxLength: limit, OnChange: change})
			})
			h.send(ch('é'), ch('中'), ch('🐈'), ch('x'), input.Paste{Text: "too much"})
			mustErrIf(t, value != "é中🐈", "typing limit = %q", value)
			h.send(key(input.KeyBackspace), input.Paste{Text: "犬鳥"})
			mustErrIf(t, value != "é中犬", "paste limit = %q", value)
			h.send(key(input.KeyHome), input.Paste{Text: "x"})
			mustErrIf(t, value != "é中犬", "full insertion changed suffix: %q", value)
			if multiline {
				h.send(key(input.KeyEnter))
				mustErrIf(t, value != "é中犬", "Enter exceeds limit: %q", value)
			}
			limit = 0
			h.frame()
			h.send(input.Paste{Text: "AB"})
			mustErrIf(t, value != "ABé中犬", "unlimited insertion = %q", value)
			value, limit = "already too long", 2
			h.frame()
			h.send(input.Paste{Text: "X"})
			mustErrIf(t, value != "already too long", "over-limit controlled value changed: %q", value)
		})
	}
}

func TestTextOnPaste(t *testing.T) {
	for _, multiline := range []bool{false, true} {
		t.Run(map[bool]string{false: "Input", true: "TextArea"}[multiline], func(t *testing.T) {
			value, raw, consume := "before", "", true
			changes := 0
			h := newHarness(t, 20, 3, func() view.Element {
				change := func(text string) { value = text; changes++ }
				paste := func(text string) bool { raw = text; return consume }
				if multiline {
					return view.E(TextArea{Value: value, OnChange: change, OnPaste: paste})
				}
				return view.E(Input{Value: value, OnChange: change, OnPaste: paste})
			})
			text := "image\r\n\x1bpath"
			h.send(input.Paste{Text: text})
			mustErrIf(t, raw != text || value != "before" || changes != 0, "interception: raw=%q, value=%q, changes=%d", raw, value, changes)
			consume = false
			h.send(input.Paste{Text: text})
			expected := "image pathbefore"
			if multiline {
				expected = "image\npathbefore"
			}
			mustErrIf(t, value != expected || changes != 1, "unconsumed paste = %q, changes=%d", value, changes)
		})
	}
}

type pasteRoot struct{ handle func(string) bool }

func (pasteRoot) Layout(n *view.Node, constraints layout.Constraints) layout.Size {
	if n.Len() > 0 {
		n.LayoutChild(0, constraints)
	}
	return constraints.Max()
}

func (pasteRoot) Draw(*view.Node, *view.Canvas) {}

func (root pasteRoot) Handle(_ *view.Node, event view.Event) bool {
	paste, ok := event.(view.PasteEvent)
	return ok && root.handle(paste.Text)
}

func TestPasteBubblesToRootWithoutFocus(t *testing.T) {
	got := ""
	h := newHarness(t, 10, 1, func() view.Element {
		return view.E(pasteRoot{handle: func(text string) bool { got = text; return true }}, Label("no focus"))
	})
	mustErrIf(t, h.tree.Focused() != nil, "test unexpectedly has focus")
	mustErrIf(t, !h.tree.Dispatch(input.Paste{Text: "raw\r\ntext"}) || got != "raw\r\ntext", "root did not consume raw paste: %q", got)
}

func TestReadOnlyPasteBubbles(t *testing.T) {
	for _, multiline := range []bool{false, true} {
		got := ""
		h := newHarness(t, 10, 2, func() view.Element {
			child := view.E(Input{AutoFocused: true})
			if multiline {
				child = view.E(TextArea{AutoFocused: true})
			}
			return view.E(pasteRoot{handle: func(text string) bool { got = text; return false }}, child)
		})
		mustErrIf(t, h.tree.Focused() == nil, "read-only widget is not focused")
		mustErrIf(t, h.tree.Dispatch(input.Paste{Text: "unhandled"}) || got != "unhandled", "read-only paste did not bubble: %q", got)
	}
}

func TestTextAreaLargePaste(t *testing.T) {
	value := ""
	h := newHarness(t, 80, 10, func() view.Element {
		return view.E(TextArea{Value: value, OnChange: func(text string) { value = text }})
	})
	paste := strings.Repeat("a", 1<<20)
	start := time.Now()
	h.send(input.Paste{Text: paste})
	elapsed := time.Since(start)
	mustErrIf(t, value != paste, "large paste was truncated or changed")
	mustErrIf(t, elapsed >= 2*time.Second, "1 MiB paste took %s (limit 2s)", elapsed)
	t.Logf("1 MiB paste and frame: %s", elapsed)
}

func TestTabCloseInteractions(t *testing.T) {
	for _, gesture := range []string{"mark", "middle title", "middle mark", "keyboard"} {
		t.Run(gesture, func(t *testing.T) {
			active := 0
			var closed []int
			h := newHarness(t, 30, 1, func() view.Element {
				return view.E(TabBar{Titles: []string{"One", "Two"}, Active: active, OnChange: func(index int) { active = index }, OnClose: func(index int) { closed = append(closed, index) }})
			})
			h.want(" One ×   Two ×")
			want := 1
			switch gesture {
			case "mark":
				h.send(click(13, 0)...)
			case "middle title":
				h.send(input.Mouse{X: 9, Y: 0, Button: input.ButtonMiddle, Action: input.MousePress}, input.Mouse{X: 9, Y: 0, Button: input.ButtonMiddle, Action: input.MouseRelease})
			case "middle mark":
				h.send(input.Mouse{X: 13, Y: 0, Button: input.ButtonMiddle, Action: input.MousePress}, input.Mouse{X: 13, Y: 0, Button: input.ButtonMiddle, Action: input.MouseRelease})
			case "keyboard":
				want = 0
				h.send(ctrl('w'))
			}
			mustErrIf(t, len(closed) != 1 || closed[0] != want || active != 0, "closed=%v active=%d; want close %d without activation", closed, active, want)
		})
	}
}

func TestTabCloseHoverIsSeparate(t *testing.T) {
	h := newHarness(t, 30, 1, func() view.Element {
		return view.E(TabBar{Titles: []string{"One", "Two"}, OnClose: func(int) {}})
	})
	before := h.buf.At(9, 0).Style
	h.send(input.Mouse{X: 13, Y: 0, Action: input.MouseMove})
	mustErrIf(t, h.buf.At(13, 0).Style != Theme.ButtonHover, "close mark did not highlight")
	mustErrIf(t, h.buf.At(9, 0).Style != before, "close hover highlighted the title")
	title := h.tree.Find(func(node *view.Node) bool {
		widget, ok := node.Widget().(tabTitle)
		return ok && widget.index == 1
	})
	mustErrIf(t, title == nil || title.Hovered(), "close mark must not be inside the title's hover ancestry")
	h.send(input.Mouse{X: 9, Y: 0, Action: input.MouseMove})
	mustErrIf(t, h.buf.At(9, 0).Style != Theme.ButtonHover || h.buf.At(13, 0).Style != before, "title hover did not stay separate from close hover")
}

func TestTabCloseReleaseOutside(t *testing.T) {
	closed := false
	h := newHarness(t, 30, 1, func() view.Element {
		return view.E(TabBar{Titles: []string{"One"}, OnClose: func(int) { closed = true }})
	})
	h.send(press(5, 0), drag(20, 0), release(20, 0))
	mustErrIf(t, closed, "close fired after release outside")
}

func TestTabKeyboardAndWheel(t *testing.T) {
	active := 1
	h := newHarness(t, 40, 1, func() view.Element {
		return view.E(TabBar{Titles: []string{"One", "Two", "Three"}, Active: active, OnChange: func(index int) { active = index }})
	})
	for _, step := range []struct {
		event input.Event
		want  int
	}{
		{key(input.KeyHome), 0},
		{key(input.KeyLeft), 0},
		{key(input.KeyEnd), 2},
		{key(input.KeyRight), 2},
		{input.Mouse{X: 1, Button: input.ButtonWheelUp}, 1},
		{wheelDown(1, 0), 2},
		{input.Mouse{X: 1, Button: input.ButtonWheelLeft}, 1},
		{input.Mouse{X: 1, Button: input.ButtonWheelRight}, 2},
	} {
		h.send(step.event)
		mustErrIf(t, active != step.want, "after %+v active=%d, want %d", step.event, active, step.want)
	}
	mustErrIf(t, h.tree.Dispatch(ctrl('w')), "ctrl+w was consumed without OnClose")
}

func TestTabOverflowAndActiveVisibility(t *testing.T) {
	active := 0
	h := newHarness(t, 15, 1, func() view.Element {
		return view.E(TabBar{Titles: []string{"Alpha", "Beta", "Gamma", "Delta"}, Active: active, OnChange: func(index int) { active = index }})
	})
	if !strings.HasSuffix(h.lines()[0], "›") || strings.HasPrefix(h.lines()[0], "‹") {
		t.Fatalf("initial markers: %q", h.lines()[0])
	}
	h.send(click(14, 0)...)
	if !strings.HasPrefix(h.lines()[0], "‹") || !strings.HasSuffix(h.lines()[0], "›") {
		t.Fatalf("scrolled markers: %q", h.lines()[0])
	}
	h.send(click(0, 0)...)
	if strings.HasPrefix(h.lines()[0], "‹") || !strings.Contains(h.lines()[0], "Alpha") {
		t.Fatalf("left marker did not scroll back: %q", h.lines()[0])
	}
	h.send(key(input.KeyEnd))
	if active != 3 || !strings.HasPrefix(h.lines()[0], "‹") || strings.HasSuffix(h.lines()[0], "›") || !strings.Contains(h.lines()[0], "Delta") {
		t.Fatalf("active last tab not revealed: %q, active=%d", h.lines()[0], active)
	}
	for _, index := range []int{2, 1, 0, 3} {
		active = index
		h.frame()
		node := h.tree.Find(func(node *view.Node) bool {
			title, ok := node.Widget().(tabTitle)
			return ok && title.index == active
		})
		mustErrIf(t, node == nil || node.Visible() != node.Rect(), "active tab %d is clipped", active)
	}
	h.buf = cell.NewBuffer(50, 1)
	h.frame()
	if strings.ContainsAny(h.lines()[0], "‹›") || !strings.HasPrefix(h.lines()[0], " Alpha") {
		t.Fatalf("resize did not reset overflow: %q", h.lines()[0])
	}
}

func TestTabNarrowAndEmpty(t *testing.T) {
	for _, width := range []int{0, 1, 2, 3} {
		for _, titles := range [][]string{nil, {"A very long title", "中"}} {
			newHarness(t, width, 1, func() view.Element {
				return view.E(TabBar{Titles: titles, Active: 10, OnClose: func(int) { t.Fatal("closed invalid tab") }})
			}).send(ctrl('w'))
		}
	}
}

func TestTabsRetainIndependentListState(t *testing.T) {
	active := 0
	h := newHarness(t, 20, 4, func() view.Element {
		content := view.E(List{Count: 20, Selected: -1, NoBar: true, Row: func(index int, _ bool) view.Element {
			return Label(fmt.Sprintf("tab %d row %d", active, index))
		}})
		return Tabs([]string{"One", "Two"}, active, func(index int) { active = index }, content)
	})
	h.send(wheelDown(1, 2))
	if h.lines()[1] != "tab 0 row 3" {
		t.Fatalf("first tab did not scroll: %v", h.lines())
	}
	h.send(click(7, 0)...)
	if h.lines()[1] != "tab 1 row 0" {
		t.Fatalf("second tab inherited scroll: %v", h.lines())
	}
	h.send(wheelDown(1, 2), wheelDown(1, 2))
	h.send(click(1, 0)...)
	if h.lines()[1] != "tab 0 row 3" {
		t.Fatalf("first tab lost scroll: %v", h.lines())
	}
	h.send(click(7, 0)...)
	if h.lines()[1] != "tab 1 row 6" {
		t.Fatalf("second tab lost scroll: %v", h.lines())
	}
}

func TestTabsRetainIndependentCarets(t *testing.T) {
	active := 0
	values := []string{"alpha", "bravo"}
	h := newHarness(t, 20, 2, func() view.Element {
		return Tabs([]string{"One", "Two"}, active, func(index int) { active = index }, view.E(Input{Value: values[active], AutoFocused: true, OnChange: func(text string) { values[active] = text }}))
	})
	h.send(key(input.KeyEnd))
	active = 1
	h.frame()
	h.send(ch('1'))
	active = 0
	h.frame()
	h.send(ch('0'))
	mustErrIf(t, values[0] != "alpha0" || values[1] != "1bravo", "carets leaked between tabs: %v", values)
}
