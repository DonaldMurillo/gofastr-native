package desktop

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// viewClock is a clock the view tests move by hand.
type viewClock struct{ at time.Time }

func (c *viewClock) now() time.Time          { return c.at }
func (c *viewClock) advance(d time.Duration) { c.at = c.at.Add(d) }

type viewCall struct {
	action string
	values map[string]string
}

// viewHarness is a host laid out without a window, with what its nodes
// dispatched and opened.
type viewHarness struct {
	t      *testing.T
	host   *viewHost
	clock  *viewClock
	calls  []viewCall
	opened []string
	root   *nativeui.View
}

func newViewHarness(t *testing.T, root nativeui.View, w, h float64) *viewHarness {
	t.Helper()
	vh := &viewHarness{t: t, clock: &viewClock{at: time.Unix(1_700_000_000, 0)}}
	vh.host = newViewHost(vh.clock.now, approxViewText{})
	// Tests do not follow this machine's Reduce Motion setting.
	vh.host.reduceMotion = func() bool { return false }
	vh.set(root, w, h)
	return vh
}

// set shows root, as a new tree from a refresh or a patch would arrive.
func (vh *viewHarness) set(root nativeui.View, w, h float64) {
	vh.root = &root
	vh.host.update(viewContent{root: vh.root,
		dispatch: func(action string, values map[string]string) {
			vh.calls = append(vh.calls, viewCall{action, values})
		},
		navigate: func(destination string) { vh.opened = append(vh.opened, destination) },
	}, viewSize{w, h}, nil)
}

func (vh *viewHarness) item(key string) *viewItem {
	vh.t.Helper()
	it := vh.host.items[key]
	if it == nil {
		vh.t.Fatalf("no item %q", key)
	}
	return it
}

// center is the middle of an item in host pixels, where it draws now.
func (vh *viewHarness) center(key string) viewPoint {
	vh.t.Helper()
	it := vh.item(key)
	v := vh.host.visualsAt(vh.clock.now())[it.index]
	return v.m.apply(viewPoint{it.frame.W / 2, it.frame.H / 2})
}

// abs is an item's box in host pixels, ignoring transforms and scrolling.
func (vh *viewHarness) abs(key string) viewRect {
	it := vh.item(key)
	r := it.frame
	for p := it.parent; p != nil; p = p.parent {
		r.X, r.Y = r.X+p.frame.X, r.Y+p.frame.Y
	}
	return r
}

func (vh *viewHarness) tap(p viewPoint) bool {
	if !vh.host.pointerDown(p, false) {
		return false
	}
	return vh.host.pointerUp(p, true)
}

func viewNear(a, b float64) bool { return math.Abs(a-b) < 0.01 }

func rectNear(a, b viewRect) bool {
	return viewNear(a.X, b.X) && viewNear(a.Y, b.Y) && viewNear(a.W, b.W) && viewNear(a.H, b.H)
}

func sized(v nativeui.View, w, h float64) nativeui.View {
	st := nativeui.ViewStyle{}
	if v.Style != nil {
		st = *v.Style
	}
	st.Width, st.Height = w, h
	return v.WithStyle(st)
}

func TestViewStacksPlaceFixedFlexibleAndSpacerChildren(t *testing.T) {
	root := nativeui.VStack(10,
		nativeui.TextNode("Hello", nil).WithID("text"),
		nativeui.Box().WithID("box").WithStyle(nativeui.ViewStyle{Height: 40}),
		nativeui.Spacer(1).WithID("gap"),
		nativeui.ButtonNode("Go", "go", nil).WithID("go"),
	).WithStyle(nativeui.ViewStyle{Padding: nativeui.UniformPadding(8)})
	vh := newViewHarness(t, root, 300, 400)
	line := viewFont{size: 14}.lineHeight()
	if got, want := vh.abs("#text"), (viewRect{8, 8, 284, line}); !rectNear(got, want) {
		t.Fatalf("text %+v, want %+v", got, want)
	}
	if got := vh.abs("#box"); !rectNear(got, viewRect{8, 8 + line + 10, 284, 40}) {
		t.Fatalf("box %+v", got)
	}
	button := vh.abs("#go")
	if want := max(float64(viewButtonMinH), line+2*viewButtonPadY); !viewNear(button.H, want) || !viewNear(button.Y+button.H, 392) {
		t.Fatalf("button %+v, want height %v ending at 392", button, want)
	}
	gap := vh.abs("#gap")
	if !viewNear(gap.Y, 8+line+10+40+10) || !viewNear(gap.Y+gap.H+10, button.Y) {
		t.Fatalf("spacer %+v does not fill to the button at %v", gap, button.Y)
	}
}

func TestViewHStackJustifyAlignFlexAndEqual(t *testing.T) {
	boxes := func(prefix string, n int) []nativeui.View {
		var out []nativeui.View
		for i := range n {
			out = append(out, sized(nativeui.Box().WithID(prefix+string(rune('a'+i))), 50, 20))
		}
		return out
	}
	row := nativeui.HStack(0, boxes("j", 3)...)
	row.Justify, row.Align = "space-between", "center"
	vh := newViewHarness(t, row, 300, 100)
	for i, want := range []float64{0, 125, 250} {
		got := vh.abs("#j" + string(rune('a'+i)))
		if !viewNear(got.X, want) || !viewNear(got.Y, 40) || !viewNear(got.H, 20) {
			t.Fatalf("box %d at %+v, want x %v centered", i, got, want)
		}
	}
	row.Justify, row.Align = "end", "bottom"
	vh.set(row, 300, 100)
	if got := vh.abs("#ja"); !viewNear(got.X, 150) || !viewNear(got.Y, 80) {
		t.Fatalf("end/bottom: %+v", got)
	}
	flex := nativeui.HStack(0,
		nativeui.Box().WithID("one").WithStyle(nativeui.ViewStyle{Flex: 1}),
		nativeui.Box().WithID("two").WithStyle(nativeui.ViewStyle{Flex: 2}),
	)
	vh.set(flex, 300, 50)
	if a, b := vh.abs("#one"), vh.abs("#two"); !viewNear(a.W, 100) || !viewNear(b.W, 200) || !viewNear(b.X, 100) || !viewNear(a.H, 50) {
		t.Fatalf("flex: %+v %+v", a, b)
	}
	equal := nativeui.HStack(10, nativeui.TextNode("a", nil).WithID("e1"), nativeui.TextNode("bbbbbbbb", nil).WithID("e2"))
	equal.Justify = "equal"
	vh.set(equal, 210, 50)
	if a, b := vh.abs("#e1"), vh.abs("#e2"); !viewNear(a.W, 100) || !viewNear(b.W, 100) || !viewNear(b.X, 110) {
		t.Fatalf("equal: %+v %+v", a, b)
	}
}

func TestViewZStackEdgeAndCornerAlignment(t *testing.T) {
	cases := map[string]viewRect{
		"top-leading":     {0, 0, 20, 10},
		"top":             {90, 0, 20, 10},
		"top-trailing":    {180, 0, 20, 10},
		"leading":         {0, 45, 20, 10},
		"center":          {90, 45, 20, 10},
		"trailing":        {180, 45, 20, 10},
		"bottom-leading":  {0, 90, 20, 10},
		"bottom":          {90, 90, 20, 10},
		"bottom-trailing": {180, 90, 20, 10},
		"":                {90, 45, 20, 10}, // fill centers a sized child
	}
	for align, want := range cases {
		z := nativeui.ZStack(sized(nativeui.Box().WithID("child"), 20, 10), nativeui.Box().WithID("other"))
		z.Align = align
		vh := newViewHarness(t, z, 200, 100)
		if got := vh.abs("#child"); !rectNear(got, want) {
			t.Errorf("align %q: %+v, want %+v", align, got, want)
		}
		if align == "" {
			if got := vh.abs("#other"); !rectNear(got, viewRect{0, 0, 200, 100}) {
				t.Errorf("fill: unsized child %+v", got)
			}
		}
	}
}

func TestViewScrollShrinksToContentUpToMaxHeight(t *testing.T) {
	rows := func(n int) []nativeui.View {
		var out []nativeui.View
		for range n {
			out = append(out, nativeui.Box().WithStyle(nativeui.ViewStyle{Height: 20}))
		}
		return out
	}
	short := nativeui.ScrollView("vertical", rows(3)...).WithID("list").WithStyle(nativeui.ViewStyle{MaxHeight: 100})
	vh := newViewHarness(t, nativeui.VStack(0, short, nativeui.TextNode("after", nil).WithID("after")), 300, 400)
	if got := vh.abs("#list"); !viewNear(got.H, 3*20+2*8) {
		t.Fatalf("short scroll height %v, want its content %v", got.H, 3*20+2*8)
	}
	if got := vh.abs("#after"); !viewNear(got.Y, 76) {
		t.Fatalf("text after the scroll at %v", got.Y)
	}
	long := nativeui.ScrollView("vertical", rows(10)...).WithID("list").WithStyle(nativeui.ViewStyle{MaxHeight: 100})
	vh.set(nativeui.VStack(0, long), 300, 400)
	list := vh.item("#list")
	if _, limit := list.scrollLimit(); !viewNear(list.frame.H, 100) || !viewNear(limit, 10*20+9*8-100) {
		t.Fatalf("long scroll %+v, limit %v", list.frame, limit)
	}
	// Without a MaxHeight a scroll area takes the room its stack gives it.
	flexible := nativeui.ScrollView("vertical", rows(2)...).WithID("list")
	vh.set(nativeui.VStack(0, nativeui.TextNode("top", nil), flexible), 300, 400)
	if got := vh.abs("#list"); !viewNear(got.H, 400-viewFont{size: 14}.lineHeight()) {
		t.Fatalf("flexible scroll %+v", got)
	}
}

func TestViewMinMaxSizingAndVerticalDivider(t *testing.T) {
	root := nativeui.VStack(0,
		nativeui.Box().WithID("min").WithStyle(nativeui.ViewStyle{MinHeight: 50}),
		nativeui.TextNode("Wide", nil).WithID("max").WithStyle(nativeui.ViewStyle{MaxWidth: 120}),
		nativeui.HStack(4, nativeui.TextNode("a", nil), nativeui.DividerNode("#FF0000", 2).WithID("rule"), nativeui.TextNode("b", nil)).WithID("row").WithStyle(nativeui.ViewStyle{Height: 30}),
	)
	vh := newViewHarness(t, root, 300, 400)
	if got := vh.abs("#min"); !viewNear(got.H, 50) {
		t.Fatalf("min height %v", got.H)
	}
	if got := vh.abs("#max"); !viewNear(got.W, 120) {
		t.Fatalf("max width %v", got.W)
	}
	if got := vh.abs("#rule"); !viewNear(got.W, 2) || !viewNear(got.H, 30) || !vh.item("#rule").vertical {
		t.Fatalf("vertical divider %+v", got)
	}
}

func TestViewTextWrapsAndEllipsizes(t *testing.T) {
	text := "one two three four five six seven eight nine ten"
	vh := newViewHarness(t, nativeui.VStack(0, nativeui.TextNode(text, nil).WithID("t")), 100, 400)
	it := vh.item("#t")
	if len(it.lines) < 3 || strings.Join(it.lines, " ") != text {
		t.Fatalf("wrapped lines %q", it.lines)
	}
	for _, line := range it.lines {
		if w := (approxViewText{}).advance(line, it.font); w > 100.5 && strings.Contains(line, " ") {
			t.Fatalf("line %q is %v wide", line, w)
		}
	}
	if !viewNear(it.frame.H, float64(len(it.lines))*it.font.lineHeight()) {
		t.Fatalf("height %v for %d lines", it.frame.H, len(it.lines))
	}
	limited := nativeui.TextNode(text, nil).WithID("t")
	limited.MaxLines = 2
	vh.set(nativeui.VStack(0, limited), 100, 400)
	if it := vh.item("#t"); len(it.lines) != 2 || !strings.HasSuffix(it.lines[1], "…") {
		t.Fatalf("two lines: %q", it.lines)
	}
}

func TestViewKeysFollowIDsAndPositions(t *testing.T) {
	root := nativeui.VStack(0,
		nativeui.Box(nativeui.TextNode("a", nil)).WithID("card"),
		nativeui.TextNode("b", nil),
	)
	_, order := buildViewItems(&root, nil)
	keys := make([]string, len(order))
	for i, it := range order {
		keys[i] = it.key
	}
	if strings.Join(keys, ",") != "/,#card,#card/0,/1" {
		t.Fatalf("keys %v", keys)
	}
	if order[0].end != 4 || order[1].end != 3 {
		t.Fatalf("subtree ends %d %d", order[0].end, order[1].end)
	}
}
